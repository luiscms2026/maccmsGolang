package assistant

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Doc is one read-only knowledge-base document (v11
// app/common/resource/admin_assistant/*.md): the file name, the title extracted
// from its first "# " heading line, and the raw markdown content.
type Doc struct {
	File    string
	Title   string
	Content string
}

// LoadDocs returns the knowledge-base documents, read fresh per call. A nil
// loader yields no docs (empty retrieval). Production wires DirDocs(...); tests
// pass a fixed slice. The knowledge base is read-only and best-effort: a
// missing or unreadable directory yields an empty slice (v11 glob() ?: []),
// never an error.
type LoadDocs func() []Doc

// DirDocs returns a LoadDocs that reads every *.md file in dir (sorted by file
// name, matching v11 glob + sort), extracting each title from its first "# "
// heading line. Directories are skipped; unreadable files are skipped. The
// directory is never written to.
func DirDocs(dir string) LoadDocs {
	return func() []Doc {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		var files []string
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			files = append(files, filepath.Join(dir, e.Name()))
		}
		sort.Strings(files)

		docs := make([]Doc, 0, len(files))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			content := string(b)
			docs = append(docs, Doc{
				File:    filepath.Base(f),
				Title:   extractTitle(content),
				Content: content,
			})
		}
		return docs
	}
}

// extractTitle returns the text after the first "# " heading line, or "" when
// there is none (v11 AdminAssistantService::extractTitle). Lines are split on
// CRLF, LF or CR (v11 /\r\n|\r|\n/); a trailing CR is removed by TrimSpace.
func extractTitle(content string) string {
	for _, line := range strings.FieldsFunc(content, func(r rune) bool {
		return r == '\r' || r == '\n'
	}) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return ""
}
