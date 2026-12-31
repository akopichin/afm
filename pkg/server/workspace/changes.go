package workspace

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/akopichin/afm/contracts/gitcmd"
)

// Rename/copy detection is disabled, so there are no old+new path triples.
type nameStatusRec struct {
	status byte
	path   string
}

// R/C never appear with --no-renames.
func mapStatus(s byte) (ChangeStatus, bool) {
	switch s {
	case 'A':
		return ChangeAdded, true
	case 'D':
		return ChangeDeleted, true
	case 'M', 'T', 'U':
		return ChangeModified, true
	default:
		return "", false
	}
}

func parseNameStatusZ(data []byte, truncated bool) ([]nameStatusRec, error) {
	fields := splitZ(data)
	// git -z terminates every field with NUL, so complete output ends in NUL.
	if len(data) > 0 && data[len(data)-1] != 0 {
		if !truncated {
			return nil, ErrReadFailed
		}
		if len(fields) > 0 {
			fields = fields[:len(fields)-1]
		}
	}
	recs := make([]nameStatusRec, 0, len(fields)/2)
	for i := 0; i+1 < len(fields); i += 2 {
		st := fields[i]
		if len(st) != 1 {
			return nil, ErrReadFailed
		}
		if _, ok := mapStatus(st[0]); !ok {
			return nil, ErrReadFailed
		}
		recs = append(recs, nameStatusRec{status: st[0], path: string(fields[i+1])})
	}
	// A status without a path is malformed unless the byte cap fired.
	if len(fields)%2 != 0 && !truncated {
		return nil, ErrReadFailed
	}
	return recs, nil
}

func parseUntrackedZ(data []byte) []string {
	fields := splitZ(data)
	// A field without a NUL is a byte-cap fragment.
	if len(data) > 0 && data[len(data)-1] != 0 && len(fields) > 0 {
		fields = fields[:len(fields)-1]
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		out = append(out, string(f))
	}
	return out
}

func splitZ(data []byte) [][]byte {
	parts := bytes.Split(data, []byte{0})
	if n := len(parts); n > 0 && len(parts[n-1]) == 0 {
		parts = parts[:n-1]
	}
	return parts
}

// Per git process; the rest is discarded and the result flagged truncated. A var for tests.
var maxChangesOutputBytes = 4 << 20

// Exceeding it sets Truncated. A var for tests.
var maxChangesEntries = 5000

// Keeps draining past the cap so the child is never blocked on a full pipe.
type cappedBuffer struct {
	buf      bytes.Buffer
	cap      int
	overflow bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.cap - c.buf.Len(); room > 0 {
		if len(p) <= room {
			c.buf.Write(p)
		} else {
			c.buf.Write(p[:room])
			c.overflow = true
		}
	} else if len(p) > 0 {
		c.overflow = true
	}
	return len(p), nil
}

// Hardened: no shell, pager or repo fsmonitor, verified --git-dir, allowlisted --work-tree.
func gitCmd(ctx context.Context, gitDir, workTree string, args ...string) *exec.Cmd {
	full := append([]string{
		"--no-pager",
		"-c", "core.fsmonitor=false",
		"--git-dir=" + gitDir,
		"--work-tree=" + workTree,
	}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	// --git-dir/--work-tree do not override index/object/config paths from GIT_* env.
	cmd.Env = append(gitcmd.SanitizeEnv(cmd.Environ()), "GIT_OPTIONAL_LOCKS=0")
	return cmd
}

// stderr is never returned to the client.
func runGitChanges(ctx context.Context, gitDir, workTree string, args ...string) ([]byte, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := gitCmd(cctx, gitDir, workTree, args...)
	out := &cappedBuffer{cap: maxChangesOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return nil, false, ErrReadFailed
	}
	return out.buf.Bytes(), out.overflow, nil
}

// A non-zero exit is a benign signal here.
func gitProbe(ctx context.Context, gitDir, workTree string, args ...string) (exitZero bool, stdout []byte, err error) {
	cctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	out, rerr := gitCmd(cctx, gitDir, workTree, args...).Output()
	if rerr == nil {
		return true, out, nil
	}
	if cctx.Err() != nil {
		return false, nil, ErrReadFailed
	}
	var exitErr *exec.ExitError
	if errors.As(rerr, &exitErr) {
		return false, nil, nil
	}
	return false, nil, ErrReadFailed
}

// (true, nil): HEAD peels to a commit.
func headState(ctx context.Context, gitDir, workTree string) (bool, error) {
	ok, _, err := gitProbe(ctx, gitDir, workTree, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return false, err
	}
	if ok {
		return true, nil
	}
	// A genuinely unborn repo has a symbolic HEAD to a branch that does not exist yet.
	symOK, refBytes, err := gitProbe(ctx, gitDir, workTree, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return false, err
	}
	ref := strings.TrimSpace(string(refBytes))
	if !symOK || ref == "" {
		return false, ErrReadFailed // a detached HEAD that won't peel is corrupt
	}
	_, oidBytes, err := gitProbe(ctx, gitDir, workTree, "for-each-ref", "--format=%(objectname)", ref)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(string(oidBytes)) != "" {
		return false, ErrReadFailed // an oid that HEAD can't peel is a corrupt object
	}
	return false, nil
}

// Selectable is resolved by the caller on the capped survivors.
func aggregateChanges(tracked, untracked []Change) (entries []Change, truncated bool) {
	byPath := make(map[string]Change, len(tracked)+len(untracked))
	for _, c := range tracked {
		byPath[c.Path] = c
	}
	for _, u := range untracked {
		existing, ok := byPath[u.Path]
		switch {
		case !ok:
			byPath[u.Path] = u
		case existing.Status == ChangeDeleted:
			// Deleted from the index but re-created untracked is a modification.
			byPath[u.Path] = Change{Name: u.Name, Path: u.Path, Status: ChangeModified}
		default:
		}
	}

	entries = make([]Change, 0, len(byPath))
	for _, c := range byPath {
		entries = append(entries, c)
	}
	slices.SortFunc(entries, func(a, b Change) int {
		if c := cmp.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)); c != 0 {
			return c
		}
		return cmp.Compare(a.Path, b.Path)
	})
	if len(entries) > maxChangesEntries {
		entries = entries[:maxChangesEntries]
		truncated = true
	}
	return entries, truncated
}

// base mode: committed branch work of linked worktrees, no untracked. rootID must itself be a git repo root.
func (fs *fsImpl) Changes(ctx context.Context, rootID string, mode ChangeMode) (ChangeList, error) {
	if err := ctx.Err(); err != nil {
		return ChangeList{}, err
	}
	if mode == ChangeModeBase {
		return fs.changesBase(ctx, rootID)
	}
	if mode != ChangeModeIndex && mode != ChangeModeHead {
		return ChangeList{}, ErrInvalidRootOrPath
	}
	rh, _, err := fs.resolve(rootID, ".")
	if err != nil {
		return ChangeList{}, err
	}
	gitDir, _, ok := findGitDir(rh, ".")
	if !ok {
		return ChangeList{}, ErrDiffUnavailable
	}
	workTree := rh.root.Path

	var (
		tracked  []Change
		byteTrun bool
	)
	untrackedArgs := []string{"ls-files", "--others", "--exclude-standard", "-z", "--"}

	unbornHead := false
	useDiff := mode == ChangeModeIndex
	if mode == ChangeModeHead {
		has, herr := headState(ctx, gitDir, workTree)
		if herr != nil {
			return ChangeList{}, herr
		}
		useDiff = has
		if !has {
			// Unborn repo: everything on disk is "added".
			unbornHead = true
			untrackedArgs = []string{"ls-files", "--cached", "--others", "--exclude-standard", "-z", "--"}
		}
	}

	if useDiff {
		diffArgs := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-status", "-z"}
		if mode == ChangeModeHead {
			diffArgs = append(diffArgs, "HEAD")
		}
		diffArgs = append(diffArgs, "--")
		out, trun, derr := runGitChanges(ctx, gitDir, workTree, diffArgs...)
		if derr != nil {
			return ChangeList{}, derr
		}
		byteTrun = byteTrun || trun
		recs, perr := parseNameStatusZ(out, trun)
		if perr != nil {
			return ChangeList{}, perr
		}
		tracked, err = fs.recsToChanges(ctx, recs)
		if err != nil {
			return ChangeList{}, err
		}
	}

	uout, utrun, uerr := runGitChanges(ctx, gitDir, workTree, untrackedArgs...)
	if uerr != nil {
		return ChangeList{}, uerr
	}
	byteTrun = byteTrun || utrun
	untracked, err := fs.pathsToChanges(ctx, rh, parseUntrackedZ(uout), unbornHead)
	if err != nil {
		return ChangeList{}, err
	}

	// Cap before per-file opens so syscalls are bounded by maxChangesEntries.
	entries, capTrun := aggregateChanges(tracked, untracked)
	if err := fs.resolveSelectable(ctx, rh, entries); err != nil {
		return ChangeList{}, err
	}
	return ChangeList{Entries: entries, Truncated: byteTrun || capTrun}, nil
}

// Paths are under the worktree's RelDir so the per-file diff opens them with the same fork base.
// Diffs the captured HEAD sha, so a concurrent commit or reset cannot desync the listing.
func (fs *fsImpl) changesBase(ctx context.Context, rootID string) (ChangeList, error) {
	rh, _, err := fs.resolve(rootID, ".")
	if err != nil {
		return ChangeList{}, err
	}
	gitDir, _, ok := findGitDir(rh, ".")
	if !ok {
		return ChangeList{}, ErrDiffUnavailable
	}
	workTree := rh.root.Path

	mainOut, mainOK, err := runGit(ctx, gitDir, "rev-parse", "HEAD")
	if err != nil {
		return ChangeList{}, ErrReadFailed
	}
	if !mainOK {
		return ChangeList{}, nil // unborn main HEAD: no base
	}
	mainRef := firstLine(string(mainOut))

	wts, byteTrun, werr := enumerateLinkedWorktrees(ctx, gitDir, workTree, rh.root.Path)
	if werr != nil {
		return ChangeList{}, ErrReadFailed
	}

	var recs []nameStatusRec
	for _, w := range wts {
		// Stop spawning git at the entry cap: bounds memory and process count.
		if len(recs) >= maxChangesEntries {
			byteTrun = true
			break
		}
		fork, ferr := forkPoint(ctx, gitDir, w.Head, mainRef)
		if ferr != nil {
			return ChangeList{}, ErrReadFailed
		}
		if fork == "" {
			continue // no common ancestor
		}
		out, trun, derr := runGitChanges(ctx, gitDir, workTree,
			"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-status", "-z", fork, w.Head, "--")
		if derr != nil {
			return ChangeList{}, derr
		}
		byteTrun = byteTrun || trun
		wrecs, parseErr := parseNameStatusZ(out, trun)
		if parseErr != nil {
			return ChangeList{}, parseErr
		}
		for i := range wrecs {
			wrecs[i].path = w.RelDir + "/" + wrecs[i].path
		}
		recs = append(recs, wrecs...)
	}

	tracked, err := fs.recsToChanges(ctx, recs)
	if err != nil {
		return ChangeList{}, err
	}
	entries, capTrun := aggregateChanges(tracked, nil)
	if err := fs.resolveSelectable(ctx, rh, entries); err != nil {
		return ChangeList{}, err
	}
	return ChangeList{Entries: entries, Truncated: byteTrun || capTrun}, nil
}

// Selectable is resolved after capping.
func (fs *fsImpl) recsToChanges(ctx context.Context, recs []nameStatusRec) ([]Change, error) {
	out := make([]Change, 0, len(recs))
	for _, r := range recs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		status, ok := mapStatus(r.status)
		if !ok {
			continue
		}
		clean, ok := fs.validGitPath(r.path)
		if !ok {
			continue
		}
		out = append(out, Change{Name: path.Base(clean), Path: clean, Status: status})
	}
	return out, nil
}

// Existence is probed before the cap so a missing path never takes a slot.
func (fs *fsImpl) pathsToChanges(ctx context.Context, rh *rootHandle, paths []string, dropMissing bool) ([]Change, error) {
	out := make([]Change, 0, len(paths))
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clean, ok := fs.validGitPath(p)
		if !ok {
			continue
		}
		if dropMissing && !fs.existsInWorktree(rh, clean) {
			continue
		}
		out = append(out, Change{Name: path.Base(clean), Path: clean, Status: ChangeAdded})
	}
	return out, nil
}

// One openat+fstat per non-deleted path.
func (fs *fsImpl) resolveSelectable(ctx context.Context, rh *rootHandle, entries []Change) error {
	for i := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entries[i].Status == ChangeDeleted {
			continue
		}
		entries[i].Selectable = fs.isSelectable(rh, entries[i].Path)
	}
	return nil
}

// Also rejects hidden .git/.afm; ok=false drops the path.
func (fs *fsImpl) validGitPath(p string) (string, bool) {
	if !utf8.ValidString(p) {
		return "", false
	}
	clean, err := validateRelPath(p)
	if err != nil || clean == "." {
		return "", false
	}
	return clean, true
}

// Decided by a real open + fstat, not by trusting git's name.
func (fs *fsImpl) isSelectable(rh *rootHandle, clean string) bool {
	fd, err := rh.openat(clean, openFileReadNonblock)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), clean)
	st, serr := f.Stat()
	_ = f.Close()
	return serr == nil && st.Mode().IsRegular()
}

// Unlike isSelectable, any file type counts.
func (fs *fsImpl) existsInWorktree(rh *rootHandle, clean string) bool {
	fd, err := rh.openat(clean, openFileReadNonblock)
	if err == nil {
		_ = os.NewFile(uintptr(fd), clean).Close()
		return true
	}
	return !errors.Is(err, ErrNotFound)
}
