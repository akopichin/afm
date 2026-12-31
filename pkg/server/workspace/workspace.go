package workspace

// order keeps Roots() output stable.
type fsImpl struct {
	byID  map[string]*rootHandle
	order []string
}

// Needs openat2 (kernel 5.6+).
func New(roots []Root) (FS, error) {
	fs := &fsImpl{byID: map[string]*rootHandle{}}
	for _, r := range roots {
		dirf, err := openRootDir(r.Path)
		if err != nil {
			continue // missing mount or unsupported OS: skip this root
		}
		if err := probeOpenat2Supported(dirf); err != nil {
			// ENOSYS or unsupported OS: capability off entirely.
			_ = closeFD(dirf)
			return &fsImpl{byID: map[string]*rootHandle{}}, nil
		}
		fs.order = append(fs.order, r.ID)
		fs.byID[r.ID] = &rootHandle{root: r, dirf: dirf}
	}
	return fs, nil
}

// The single lookup and validation gate for every read path.
func (fs *fsImpl) resolve(rootID, relPath string) (*rootHandle, string, error) {
	h, ok := fs.byID[rootID]
	if !ok {
		return nil, "", ErrInvalidRootOrPath
	}
	clean, err := validateRelPath(relPath)
	if err != nil {
		return nil, "", err
	}
	return h, clean, nil
}

// The absolute Path is never exposed.
func (fs *fsImpl) Roots() []RootView {
	views := make([]RootView, 0, len(fs.order))
	for _, id := range fs.order {
		r := fs.byID[id].root
		views = append(views, RootView{
			ID:            r.ID,
			Label:         r.Label,
			Kind:          r.Kind,
			MountReadOnly: r.MountReadOnly,
		})
	}
	return views
}

func (fs *fsImpl) Close() error {
	var firstErr error
	for _, h := range fs.byID {
		if err := closeFD(h.dirf); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
