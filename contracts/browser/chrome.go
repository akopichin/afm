package browser

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Records which afm process owns a profile dir, so only dirs of dead owners are swept.
const ownerMarkerName = "owner.json"

type ownerMarker struct {
	PID   int    `json:"pid"`
	Epoch string `json:"epoch"`
}

type chromeConn struct {
	cmd        *exec.Cmd
	toChrome   *os.File // we write CDP requests here (browser reads fd 3)
	fromChrome *os.File // we read CDP messages here (browser writes fd 4)
	profileDir string
}

// launchChrome starts a dedicated Chrome; the pipe fds become the child's fd 3 (input) and 4 (output).
func launchChrome(chromePath, profileDir string, headless bool) (*chromeConn, error) {
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return nil, fmt.Errorf("browser: profile dir: %w", err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("browser: input pipe: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, fmt.Errorf("browser: output pipe: %w", err)
	}

	args := []string{
		"--remote-debugging-pipe",
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-sync",
		"about:blank",
	}
	if headless {
		args = append(args, "--headless=new")
	}
	cmd := exec.Command(chromePath, args...)
	cmd.ExtraFiles = []*os.File{inR, outW}
	setPgid(cmd)

	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, fmt.Errorf("browser: launch chrome: %w", err)
	}
	inR.Close()
	outW.Close()

	return &chromeConn{cmd: cmd, toChrome: inW, fromChrome: outR, profileDir: profileDir}, nil
}

func (c *chromeConn) close() {
	if c == nil {
		return
	}
	if c.cmd != nil && c.cmd.Process != nil {
		killProcessGroup(c.cmd)
		_ = c.cmd.Wait() // reap the killed process so it does not linger as a zombie
	}
	if c.toChrome != nil {
		c.toChrome.Close()
	}
	if c.fromChrome != nil {
		c.fromChrome.Close()
	}
}

func writeOwnerMarker(profileDir string, pid int, epoch string) error {
	data, err := json.Marshal(ownerMarker{PID: pid, Epoch: epoch})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(profileDir, ownerMarkerName), data, 0o600)
}

func sweepStaleProfiles(parent string, isAlive func(int) bool) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(parent, e.Name())
		data, err := os.ReadFile(filepath.Join(dir, ownerMarkerName))
		if err != nil {
			continue // no readable marker: not provably ours
		}
		var m ownerMarker
		if json.Unmarshal(data, &m) != nil || m.PID <= 0 {
			continue
		}
		if !isAlive(m.PID) {
			_ = os.RemoveAll(dir)
		}
	}
}
