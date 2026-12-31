package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akopichin/afm/contracts/activity"
	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/runfile"
	"github.com/akopichin/afm/pkg/server"
)

// A client never names a path: it passes an opaque ID that resolves only to one of these.
const (
	kindPlan    = "plan"
	kindSummary = "summary"
	kindImage   = "image"
	// A "./" artifact declared in flow.yaml, resolved against the current registry on every read.
	kindDeclared = "declared"

	planFile  = "plan.md"
	parentDir = ".."
)

const (
	defaultTextPage = 32 << 10
	maxTextPage     = 64 << 10
	// A larger file is not a plan or summary a model can use.
	maxTextFile     = 4 << 20
	maxInline       = 1 << 20
	maxStageImages  = 20
	maxDeclared     = 50
	artifactsSubdir = "artifacts"
)

// Same charset as the dashboard route.
var safeName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

const (
	codeUnavailable = "unavailable"
	codeTooLarge    = "too_large"
	codeNotText     = "not_text"
)

type artifactRef struct {
	ID      string `json:"artifact_id"`
	Kind    string `json:"kind"`
	StageID string `json:"stage_id"`
	Name    string `json:"name"`
	URI     string `json:"uri"`
}

type artifactSpec struct {
	kind, stageID, name string
	rel                 string
}

func (s *Service) refFor(spec artifactSpec) artifactRef {
	raw := spec.kind + "\x00" + spec.stageID + "\x00" + spec.name
	id := base64.RawURLEncoding.EncodeToString([]byte(raw))
	return artifactRef{ID: id, Kind: spec.kind, StageID: spec.stageID, Name: spec.name, URI: artifactURI(s.runID, id)}
}

func parseArtifactID(id string) (artifactSpec, error) {
	raw, err := base64.RawURLEncoding.DecodeString(id)
	parts := strings.Split(string(raw), "\x00")
	if err != nil || len(parts) != 3 {
		return artifactSpec{}, unavailable("unknown artifact_id")
	}
	spec := artifactSpec{kind: parts[0], stageID: parts[1], name: parts[2]}
	if !server.ValidStageID(spec.stageID) {
		return artifactSpec{}, unavailable("unknown artifact_id")
	}
	switch spec.kind {
	case kindPlan:
		spec.name = planFile
	case kindSummary:
		spec.name = activity.SummaryFile
	case kindImage:
		if !safeName.MatchString(spec.name) || strings.Contains(spec.name, "..") {
			return artifactSpec{}, unavailable("unknown artifact_id")
		}
	case kindDeclared:
		if spec.name == "" {
			return artifactSpec{}, unavailable("unknown artifact_id")
		}
	default:
		return artifactSpec{}, unavailable("unknown artifact_id")
	}
	return spec, nil
}

func unavailable(reason string) *ToolError {
	return &ToolError{Code: codeUnavailable, Kind: "not_found", Message: reason}
}

func (a artifactSpec) relPath() string {
	if a.rel != "" {
		return a.rel
	}
	if a.kind == kindImage {
		return path.Join(a.stageID, artifactsSubdir, a.name)
	}
	return path.Join(a.stageID, a.name)
}

// Only "./" paths inside the stage directory qualify; logs stay unreadable.
func declaredRelPath(stageID, declaredPath string) (string, bool) {
	rest, ok := strings.CutPrefix(declaredPath, "./")
	if !ok || strings.Contains(rest, "\\") {
		return "", false
	}
	clean := path.Clean(rest)
	if clean == "." || clean == parentDir || strings.HasPrefix(clean, parentDir+"/") || path.IsAbs(clean) {
		return "", false
	}
	if reservedPath(clean) {
		return "", false
	}
	return path.Join(stageID, clean), true
}

// Internal run files are never served, even when a stage declares them.
var reservedSuffixes = []string{".jsonl", ".log", ".session.json", ".question.json", ".answer.json"}

// Also their derived copies, such as dialog recovery files "<question>.raw" and "<question>.<sha>.recovery.json".
func reservedName(part string) bool {
	part = strings.ToLower(part)
	if part == "session.json" || strings.HasPrefix(part, "session.json.") {
		return true
	}
	for _, suffix := range reservedSuffixes {
		if strings.HasSuffix(part, suffix) || strings.Contains(part, suffix+".") {
			return true
		}
	}
	return false
}

func reservedPath(rel string) bool {
	return slices.ContainsFunc(strings.Split(rel, "/"), reservedName)
}

func (s *Service) declaredPath(stageID, name string) (rel, declared string, ok bool) {
	if s.cfg.Stages == nil {
		return "", "", false
	}
	for _, a := range s.cfg.Stages.StageConfigs()[stageID].Artifacts {
		if a.Name != name {
			continue
		}
		if rel, ok = declaredRelPath(stageID, a.Path); ok {
			return rel, a.Path, true
		}
	}
	return "", "", false
}

// declared comes from the caller's snapshot, so one response never mixes registry revisions.
func (s *Service) stageArtifacts(stageID string, status state.StageStatus, declared []server.DeclaredArtifact) []artifactRef {
	if s.cfg.RunDir == "" {
		return nil
	}
	root, err := os.OpenRoot(s.cfg.RunDir)
	if err != nil {
		return nil
	}
	defer root.Close()
	var refs []artifactRef
	for _, spec := range []artifactSpec{{kind: kindPlan, stageID: stageID, name: planFile}, {kind: kindSummary, stageID: stageID, name: activity.SummaryFile}} {
		if listable(root, spec.relPath()) || (spec.kind == kindPlan && status == state.StatusAwaitingApproval) {
			refs = append(refs, s.refFor(spec))
		}
	}
	refs = append(refs, s.declaredRefs(root, stageID, declared)...)
	entries, err := readDirBeneath(root, path.Join(stageID, artifactsSubdir))
	if err != nil {
		return refs
	}
	images := 0
	for _, e := range entries {
		if images == maxStageImages {
			break
		}
		spec := artifactSpec{kind: kindImage, stageID: stageID, name: e.Name()}
		if !safeName.MatchString(e.Name()) || strings.Contains(e.Name(), "..") || !hasImageExt(e.Name()) {
			continue
		}
		if listable(root, spec.relPath()) {
			refs = append(refs, s.refFor(spec))
			images++
		}
	}
	return refs
}

func (s *Service) declaredRefs(root *os.Root, stageID string, declared []server.DeclaredArtifact) []artifactRef {
	var refs []artifactRef
	for _, a := range declared {
		if len(refs) == maxDeclared {
			break
		}
		rel, ok := declaredRelPath(stageID, a.Path)
		if !ok || a.Name == "" {
			continue
		}
		if listable(root, rel) {
			refs = append(refs, s.refFor(artifactSpec{kind: kindDeclared, stageID: stageID, name: a.Name}))
		}
	}
	return refs
}

func listable(root *os.Root, rel string) bool {
	f, _, err := openArtifact(root, rel)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func hasImageExt(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

// Sorted by name like fs.ReadDir.
func readDirBeneath(root *os.Root, rel string) ([]fs.DirEntry, error) {
	dir, err := runfile.OpenBeneath(root, rel, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}

func openArtifact(root *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	if reservedPath(rel) {
		return nil, nil, errors.New("reserved file")
	}
	return runfile.Open(root, rel)
}

func readRunFile(root *os.Root, rel string, limit int64) ([]byte, error) {
	if reservedPath(rel) {
		return nil, unavailable("the artifact does not exist")
	}
	raw, err := runfile.Read(root, rel, limit)
	if errors.Is(err, runfile.ErrTooLarge) {
		return nil, &ToolError{Code: codeTooLarge, Kind: codeInvalid, Message: "the artifact is too large to read as text"}
	}
	if err != nil {
		return nil, unavailable("the artifact does not exist")
	}
	return raw, nil
}

type artifactContent struct {
	Ref        artifactRef
	Text       string
	Offset     int
	NextOffset *int
	Total      int
	Revision   string
	Redacted   bool
	Image      []byte
	ImageType  string
	ImageSize  int64
}

// Redaction runs before paging, so a secret split across pages cannot leak. maxBytes: default 32 KiB, max 64 KiB.
func (s *Service) readArtifact(ctx context.Context, id string, offset, maxBytes int) (artifactContent, error) {
	return s.readArtifactLimit(ctx, id, offset, maxBytes, maxInline)
}

// The tool inlines at most maxInline, the resource read serves any approved image.
func (s *Service) readArtifactLimit(ctx context.Context, id string, offset, maxBytes int, imageLimit int64) (artifactContent, error) {
	spec, err := parseArtifactID(id)
	if err != nil {
		return artifactContent{}, err
	}
	out := artifactContent{Ref: s.refFor(spec)}
	isImage := spec.kind == kindImage
	if spec.kind == kindDeclared {
		rel, declared, ok := s.declaredPath(spec.stageID, spec.name)
		if !ok {
			return artifactContent{}, unavailable("unknown artifact_id")
		}
		spec.rel, isImage = rel, hasImageExt(declared)
	}
	if isImage {
		return s.readImage(spec, out, imageLimit)
	}
	if offset < 0 {
		return artifactContent{}, invalidArg("offset must not be negative")
	}
	if maxBytes <= 0 {
		maxBytes = defaultTextPage
	}
	maxBytes = min(maxBytes, maxTextPage)

	raw, revision, err := s.textBytes(ctx, spec)
	if err != nil {
		return artifactContent{}, err
	}
	if !utf8.Valid(raw) {
		return artifactContent{}, &ToolError{Code: codeNotText, Kind: codeInvalid, Message: "the artifact is not valid UTF-8 text"}
	}
	text := raw
	if redacted := []byte(s.redact(string(raw))); string(redacted) != string(raw) {
		text, out.Redacted = redacted, true
	}
	out.Revision, out.Total = revision, len(text)
	start := min(offset, len(text))
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	end := min(start+maxBytes, len(text))
	for end < len(text) && end > start && !utf8.RuneStart(text[end]) {
		end--
	}
	if end == start && start < len(text) {
		return artifactContent{}, invalidArg("max_bytes is smaller than the next character; use at least 4")
	}
	out.Text, out.Offset = string(text[start:end]), start
	if end < len(text) {
		next := end
		out.NextOffset = &next
	}
	return out, nil
}

func (s *Service) textBytes(ctx context.Context, spec artifactSpec) (raw []byte, revision string, err error) {
	if spec.kind == kindPlan && s.cfg.Approval != nil && s.stageStatus(spec.stageID) == state.StatusAwaitingApproval {
		// Without a confirmed snapshot the plan is readable, but no revision is offered.
		if plan, rev, perr := s.reviewedPlan(ctx, spec.stageID); perr == nil {
			return plan, rev, nil
		}
	}
	root, err := s.openRunRoot()
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	raw, err = readRunFile(root, spec.relPath(), maxTextFile)
	return raw, "", err
}

// approve applies the same checks, so a revision is offered exactly when it is approvable.
func (s *Service) reviewedPlan(ctx context.Context, stageID string) (plan []byte, revision string, err error) {
	snap, err := s.cfg.Approval.ApprovalSnapshot(ctx, stageID)
	if err != nil {
		return nil, "", err
	}
	if snap.RunID != s.runID || snap.StageID != stageID {
		return nil, "", errUnreviewablePlan
	}
	if plan, err = s.confinedPlan(snap); err != nil {
		return nil, "", err
	}
	return plan, string(snap.Revision), nil
}

var errUnreviewablePlan = &ToolError{Code: control.CodeApprovalUnavailable, Kind: codeConflict, Message: "the plan is not a consistent UTF-8 snapshot"}

// The engine reads outside our confinement and encoding alters invalid UTF-8: a client could approve unseen text.
func (s *Service) confinedPlan(snap control.ApprovalSnapshot) ([]byte, error) {
	root, err := s.openRunRoot()
	if err != nil {
		return nil, errUnreviewablePlan
	}
	defer root.Close()
	raw, err := readRunFile(root, path.Join(snap.StageID, planFile), maxTextFile)
	if err != nil || snap.PlanMarkdown != string(raw) || !utf8.Valid(raw) {
		return nil, errUnreviewablePlan
	}
	return raw, nil
}

func (s *Service) readImage(spec artifactSpec, out artifactContent, inlineLimit int64) (artifactContent, error) {
	root, err := s.openRunRoot()
	if err != nil {
		return artifactContent{}, err
	}
	defer root.Close()
	rel := spec.relPath()
	if reservedPath(rel) {
		return artifactContent{}, unavailable("the artifact does not exist")
	}
	img, err := runfile.OpenImage(root, rel)
	switch {
	case errors.Is(err, runfile.ErrTooLarge):
		return artifactContent{}, &ToolError{Code: codeTooLarge, Kind: codeInvalid, Message: "the image is too large"}
	case errors.Is(err, runfile.ErrDimensionsTooLarge):
		return artifactContent{}, &ToolError{Code: codeTooLarge, Kind: codeInvalid, Message: "the image dimensions are too large"}
	case errors.Is(err, runfile.ErrNotImage):
		return artifactContent{}, &ToolError{Code: "unsupported_type", Kind: codeInvalid, Message: "the file is not a png, jpeg or gif image"}
	case err != nil:
		return artifactContent{}, unavailable("the artifact does not exist")
	}
	defer img.Close()
	out.ImageType, out.ImageSize = img.Type, img.Size()
	if img.Size() > inlineLimit {
		return out, nil
	}
	out.Image, err = io.ReadAll(img)
	if err != nil {
		return artifactContent{}, unavailable("the artifact changed while it was read")
	}
	return out, nil
}

func (s *Service) openRunRoot() (*os.Root, error) {
	if s.cfg.RunDir == "" {
		return nil, unavailable("the run has no directory")
	}
	root, err := os.OpenRoot(s.cfg.RunDir)
	if err != nil {
		return nil, unavailable("the run directory is not readable")
	}
	return root, nil
}

func (s *Service) stageStatus(stageID string) state.StageStatus {
	return s.cfg.Reader.Snapshot().Stages[stageID].Status
}

type artifactReadInput struct {
	ArtifactID string `json:"artifact_id" jsonschema:"opaque id from afm_run_status"`
	Offset     int    `json:"offset,omitempty" jsonschema:"byte offset of the page; use next_offset of the previous page"`
	MaxBytes   int    `json:"max_bytes,omitempty" jsonschema:"page size in bytes, default 32768, at most 65536"`
}

type textPage struct {
	ArtifactID string `json:"artifact_id"`
	Kind       string `json:"kind"`
	StageID    string `json:"stage_id"`
	Text       string `json:"text"`
	Offset     int    `json:"offset"`
	NextOffset *int   `json:"next_offset"`
	Total      int    `json:"total"`
	// Revision is of the original bytes even when Redacted is true.
	Revision string `json:"revision,omitempty"`
	Redacted bool   `json:"redacted,omitempty"`
}

func (c artifactContent) page() textPage {
	return textPage{
		ArtifactID: c.Ref.ID, Kind: c.Ref.Kind, StageID: c.Ref.StageID, Text: c.Text, Offset: c.Offset,
		NextOffset: c.NextOffset, Total: c.Total, Revision: c.Revision, Redacted: c.Redacted,
	}
}

func (s *Service) registerArtifactTool() {
	addTool(s, toolArtifactRead, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in artifactReadInput) (*sdkmcp.CallToolResult, any, error) {
		release, err := s.enter()
		if err != nil {
			return errorResult(err), nil, nil
		}
		defer release()
		content, err := s.readArtifact(ctx, in.ArtifactID, in.Offset, in.MaxBytes)
		if err != nil {
			return errorResult(err), nil, nil
		}
		if content.ImageType == "" {
			return okResult(content.page()), nil, nil
		}
		return imageResult(content), nil, nil
	})
}

func imageResult(c artifactContent) *sdkmcp.CallToolResult {
	if c.Image != nil {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.ImageContent{Data: c.Image, MIMEType: c.ImageType}}}
	}
	size := c.ImageSize
	return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.ResourceLink{
		URI: c.Ref.URI, Name: c.Ref.Name, MIMEType: c.ImageType, Size: &size,
	}}}
}
