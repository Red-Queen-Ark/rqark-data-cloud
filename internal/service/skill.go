package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"gopkg.in/yaml.v2"

	"rqark-data-cloud/internal/config"
	"rqark-data-cloud/internal/repository"
)

const (
	// maxSkillArchiveBytes is the largest archive the marketplace accepts. It is
	// the compressed size, so it has to be a separate bound from the unpacked
	// one below.
	maxSkillArchiveBytes = 32 * 1024 * 1024
	// maxSkillUncompressed caps the sum of the entries' declared sizes, which is
	// what refuses a decompression bomb before anything is written.
	maxSkillUncompressed = 256 * 1024 * 1024
	// maxSkillEntries caps the member count of one archive.
	maxSkillEntries = 2000
	// maxSkillDescriptionLen is the width of the description column.
	maxSkillDescriptionLen = 1024
	// maxSkillVersionLen is the width of the version column.
	maxSkillVersionLen = 64
)

// skillNamePattern is the whitelist a skill name has to match. The name becomes
// the archive's file name under SKILLS_PATH, so anything a path could climb with
// is refused here rather than stored.
var skillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// SkillArchiveError carries the reason one archive was refused.
type SkillArchiveError struct {
	Message string
}

// Error returns the reason shown to the client.
func (e *SkillArchiveError) Error() string { return e.Message }

// UploadSkillInput is the body accepted by POST /api/skills: the archive bytes
// and its original file name.
type UploadSkillInput struct {
	Archive []byte
}

// ListSkills returns the whole marketplace, name ascending.
func ListSkills(ctx context.Context) ([]repository.Skill, error) {
	return repository.ListSkills(ctx, config.DB)
}

// GetSkill returns one row.
func GetSkill(ctx context.Context, name string) (*repository.Skill, error) {
	if err := requireSkillName(name); err != nil {
		return nil, err
	}
	return repository.GetSkill(ctx, config.DB, name)
}

// SkillArchivePath is where the archive of one skill is stored.
func SkillArchivePath(name string) string {
	return filepath.Join(config.SkillsPath, name+".zip")
}

// UploadSkill stores an archive and its metadata. The archive is never
// unpacked: only its central directory is read, to pull SKILL.md and the
// frontmatter in it. An upload of a name that already exists replaces both the
// row and the file.
func UploadSkill(ctx context.Context, uploader uuid.UUID, in UploadSkillInput) (*repository.Skill, error) {
	if len(in.Archive) == 0 {
		return nil, &SkillArchiveError{Message: "An archive is required."}
	}
	if len(in.Archive) > maxSkillArchiveBytes {
		return nil, &SkillArchiveError{Message: "The archive is larger than the 32 MiB limit."}
	}

	meta, err := readSkillArchive(in.Archive)
	if err != nil {
		return nil, err
	}
	if err := requireSkillName(meta.Name); err != nil {
		return nil, err
	}

	path := SkillArchivePath(meta.Name)
	if err := os.MkdirAll(config.SkillsPath, 0o755); err != nil {
		return nil, err
	}

	// The archive is staged beside its destination and moved into place only
	// after the row is written, so a failed upload leaves the archive the old row
	// points at untouched.
	staged, err := writeTemp(config.SkillsPath, in.Archive)
	if err != nil {
		return nil, err
	}
	defer os.Remove(staged)

	skill := &repository.Skill{
		ID:          uuid.New(),
		Name:        meta.Name,
		Description: meta.Description,
		Version:     meta.Version,
		SizeBytes:   int64(len(in.Archive)),
		UploadedBy:  uploader,
	}
	if err := repository.UpsertSkill(ctx, config.DB, skill); err != nil {
		return nil, err
	}
	if err := os.Rename(staged, path); err != nil {
		return nil, err
	}
	return repository.GetSkill(ctx, config.DB, meta.Name)
}

// DeleteSkill removes one row and its archive. The row is removed first: it is
// what a client addresses a skill by, so a file left behind is inert, while a
// row left behind would advertise an archive that is gone.
func DeleteSkill(ctx context.Context, name string) error {
	if err := requireSkillName(name); err != nil {
		return err
	}
	if err := repository.DeleteSkill(ctx, config.DB, name); err != nil {
		return err
	}
	_ = os.Remove(SkillArchivePath(name))
	return nil
}

// ReadSkillArchive returns the archive of one skill, ready to be served. A
// missing file is reported as ErrSkillArchiveMissing rather than a bare
// os.ErrNotExist, so the handler answers 404 instead of 500.
func ReadSkillArchive(name string) ([]byte, error) {
	if err := requireSkillName(name); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(SkillArchivePath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrSkillArchiveMissing
	}
	return data, err
}

// skillMeta is what an archive says about itself.
type skillMeta struct {
	Name        string
	Description string
	Version     string
}

// readSkillArchive reads the central directory of an archive and pulls the
// frontmatter out of its SKILL.md. Nothing is written to disk here, so a
// refused archive leaves no trace.
func readSkillArchive(data []byte) (*skillMeta, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, &SkillArchiveError{Message: "That file is not a zip archive."}
	}
	if len(reader.File) > maxSkillEntries {
		return nil, &SkillArchiveError{Message: "The archive holds too many entries."}
	}

	var total uint64
	var manifest *zip.File
	for _, file := range reader.File {
		name := file.Name
		if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || hasDotDotSegment(name) {
			return nil, &SkillArchiveError{Message: "The archive has an entry that escapes its directory: " + name}
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return nil, &SkillArchiveError{Message: "The archive has a symlink entry: " + name}
		}
		total += file.UncompressedSize64
		if total > maxSkillUncompressed {
			return nil, &SkillArchiveError{Message: "The archive expands beyond the 256 MiB limit."}
		}
		if file.FileInfo().IsDir() {
			continue
		}
		base := name
		if index := strings.LastIndex(name, "/"); index >= 0 {
			base = name[index+1:]
		}
		if base == "SKILL.md" && manifest == nil {
			manifest = file
		}
	}
	if manifest == nil {
		return nil, &SkillArchiveError{Message: "The archive has no SKILL.md."}
	}

	handle, err := manifest.Open()
	if err != nil {
		return nil, &SkillArchiveError{Message: "The SKILL.md in the archive cannot be read."}
	}
	defer handle.Close()
	// A manifest is a text file; anything past the description is not needed.
	text, err := io.ReadAll(io.LimitReader(handle, 64*1024))
	if err != nil {
		return nil, &SkillArchiveError{Message: "The SKILL.md in the archive cannot be read."}
	}

	front, err := parseSkillFrontmatter(string(text))
	if err != nil {
		return nil, err
	}
	meta := &skillMeta{
		Name:        strings.TrimSpace(front["name"]),
		Description: oneLine(front["description"]),
		Version:     strings.TrimSpace(front["version"]),
	}
	if meta.Name == "" {
		return nil, &SkillArchiveError{Message: "The SKILL.md has no name."}
	}
	if err := requireSkillName(meta.Name); err != nil {
		return nil, &SkillArchiveError{Message: "The SKILL.md name must be 1 to 64 characters of lowercase letters, digits and hyphens."}
	}
	if len(meta.Description) > maxSkillDescriptionLen {
		meta.Description = truncateRunes(meta.Description, maxSkillDescriptionLen)
	}
	if len(meta.Version) > maxSkillVersionLen {
		meta.Version = truncateRunes(meta.Version, maxSkillVersionLen)
	}
	return meta, nil
}

// parseSkillFrontmatter reads the leading YAML block of a SKILL.md. A file
// without a fence has no metadata, which is an archive error rather than an
// empty name, so the caller reports "no name" either way.
func parseSkillFrontmatter(text string) (map[string]string, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(text, "---") {
		return map[string]string{}, nil
	}
	lines := strings.Split(text, "\n")
	block := []string{}
	for index := 1; index < len(lines); index++ {
		line := strings.TrimSpace(lines[index])
		if line == "---" || line == "..." {
			block = lines[1:index]
			break
		}
	}
	if block == nil {
		return map[string]string{}, nil
	}

	values := map[string]any{}
	if err := yaml.Unmarshal([]byte(strings.Join(block, "\n")), &values); err != nil {
		return nil, &SkillArchiveError{Message: "The SKILL.md frontmatter is not valid YAML."}
	}
	front := map[string]string{}
	for key, value := range values {
		text, ok := value.(string)
		if !ok {
			continue
		}
		front[key] = text
	}
	return front, nil
}

// hasDotDotSegment reports a ".." path segment, which is what lets an entry be
// written outside the directory it unpacks into.
func hasDotDotSegment(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// oneLine folds a multi-line description into the single line the marketplace
// shows and the prompt carries.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// writeAtomically writes a file beside its destination and renames it into
// place, so a failed write cannot leave half an archive under the final name.
func writeAtomically(path string, data []byte) error {
	staged, err := writeTemp(filepath.Dir(path), data)
	if err != nil {
		return err
	}
	if err := os.Rename(staged, path); err != nil {
		os.Remove(staged)
		return err
	}
	return nil
}

// writeTemp writes data to an unnamed file inside directory and returns its
// path. The caller moves it into place once the row that names it is written.
func writeTemp(directory string, data []byte) (string, error) {
	temporary, err := os.CreateTemp(directory, ".upload-*")
	if err != nil {
		return "", err
	}
	name := temporary.Name()

	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		os.Remove(name)
		return "", err
	}
	if err := temporary.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

// requireSkillName reports a name that is not on the whitelist.
func requireSkillName(name string) error {
	if !skillNamePattern.MatchString(name) {
		return &ValidationError{Message: "name must be 1 to 64 characters of lowercase letters, digits and hyphens, and must not start with a hyphen."}
	}
	return nil
}
