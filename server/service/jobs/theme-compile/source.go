package themecompile

import (
	"context"
	"errors"
)

// Source enumerates the theme template files to compile — v11
// ThemeRenderer::precompile's jobs list: every built-in theme pack's template
// file plus the Page Builder kit shared fragments. The production adapter
// enumerates the installed theme packages (object storage) and the built-in
// packs; tests and simple construction use StaticSource.
type Source interface {
	// Files returns the theme template files to compile, in a stable order.
	// An empty list is a valid (non-failing) outcome, mirroring v11's behavior
	// when the theme base path is absent.
	Files(ctx context.Context) ([]TemplateFile, error)
}

// StaticSource is an in-memory Source over a fixed file list. It returns a
// defensive copy so callers may reuse the slice safely.
type StaticSource struct {
	files []TemplateFile
}

// NewStaticSource returns a StaticSource over files (copied).
func NewStaticSource(files []TemplateFile) *StaticSource {
	return &StaticSource{files: append([]TemplateFile(nil), files...)}
}

// Files implements Source.
func (s *StaticSource) Files(context.Context) ([]TemplateFile, error) {
	if s == nil {
		return nil, errors.New("themecompile: static source not wired")
	}
	out := make([]TemplateFile, len(s.files))
	copy(out, s.files)
	return out, nil
}
