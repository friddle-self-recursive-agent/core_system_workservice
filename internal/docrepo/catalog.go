package docrepo

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

const catalogCacheLimit = 96 << 20

func catalogCacheKey(f File) File {
	f.Bytes = -1
	f.BuiltinEditable = false
	return f
}

// CatalogContent contains the beginning of a document and its metadata sidecar.
type CatalogContent struct {
	Body      []byte
	Sidecar   []byte
	Truncated bool // Body contains a prefix of the committed blob.
}

// CatalogContents reads listing metadata with one Git process per repository.
// Blobs are content-addressed by their Git SHA, so decoded prefixes may be
// reused until the cache reaches its byte budget.
func (s *Set) CatalogContents(ctx context.Context, files []File) map[File]CatalogContent {
	s.mu.Lock()
	roots := make(map[string]string, len(s.repos))
	for _, repo := range s.repos {
		roots[repo.Name] = repo.Root
	}
	s.mu.Unlock()
	result := make(map[File]CatalogContent, len(files))
	missing := make([]File, 0, len(files))
	s.cacheMu.Lock()
	if s.catalogCache == nil {
		s.catalogCache = map[File]CatalogContent{}
	}
	for _, file := range files {
		if roots[file.Repo] == "" || file.Sha == "" || strings.ContainsAny(file.Path+file.Sha, "\r\n") || validatePath(file.Repo, file.Path) != nil {
			continue
		}
		if row, ok := s.catalogCache[catalogCacheKey(file)]; ok {
			result[file] = row
			continue
		}
		missing = append(missing, file)
	}
	s.cacheMu.Unlock()
	if len(missing) == 0 {
		return result
	}
	groups := make(map[string][]File)
	for _, file := range missing {
		groups[file.Repo] = append(groups[file.Repo], file)
	}
	fetched := make(map[File]CatalogContent, len(missing))
	for repo, group := range groups {
		readCatalogBatch(ctx, roots[repo], group, fetched)
	}
	s.cacheMu.Lock()
	for file, row := range fetched {
		result[file] = row
		key := catalogCacheKey(file)
		if _, ok := s.catalogCache[key]; !ok {
			s.catalogBytes += len(row.Body) + len(row.Sidecar)
		}
		s.catalogCache[key] = row
	}
	if s.catalogBytes > catalogCacheLimit {
		// Keep the useful content-addressed entries but drop old revisions.
		fresh := make(map[File]CatalogContent, len(fetched))
		s.catalogBytes = 0
		for file, row := range fetched {
			key := catalogCacheKey(file)
			fresh[key] = row
			s.catalogBytes += len(row.Body) + len(row.Sidecar)
		}
		s.catalogCache = fresh
	}
	s.cacheMu.Unlock()
	return result
}

func readCatalogBatch(ctx context.Context, root string, files []File, result map[File]CatalogContent) {
	var input strings.Builder
	for _, file := range files {
		input.WriteString(file.Sha + "\n")
		if file.sidecarSHA != "" {
			input.WriteString(file.sidecarSHA + "\n")
		}
	}
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(input.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	defer func() {
		_ = stdout.Close()
		_ = cmd.Wait()
	}()
	reader := bufio.NewReader(stdout)
	for _, file := range files {
		body, truncated, err := readCatalogBlob(reader)
		if err != nil {
			return
		}
		var meta []byte
		if file.sidecarSHA != "" {
			meta, _, err = readCatalogBlob(reader)
			if err != nil {
				return
			}
		}
		result[file] = CatalogContent{Body: body, Sidecar: meta, Truncated: truncated}
	}
}

func readCatalogBlob(reader *bufio.Reader) ([]byte, bool, error) {
	line, err := reader.ReadString('\n')
	if err != nil {
		return nil, false, err
	}
	if strings.HasSuffix(line, " missing\n") {
		return nil, false, nil
	}
	fields := strings.Fields(line)
	if len(fields) != 3 {
		return nil, false, io.ErrUnexpectedEOF
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || size < 0 {
		return nil, false, io.ErrUnexpectedEOF
	}
	keep := min(size, 64<<10)
	if fields[1] != "blob" {
		keep = 0
	}
	content := make([]byte, keep)
	if _, err := io.ReadFull(reader, content); err != nil {
		return nil, false, err
	}
	_, err = io.CopyN(io.Discard, reader, size-keep+1)
	return content, keep < size, err
}
