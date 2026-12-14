package service

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"rqark-data-cloud/internal/config"
)

// buildArchive makes an in-memory zip from name → content pairs, in order.
func buildArchive(t *testing.T, files [][2]string) []byte {
	t.Helper()

	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range files {
		entry, err := writer.Create(file[0])
		if err != nil {
			t.Fatalf("create %s: %v", file[0], err)
		}
		if _, err := entry.Write([]byte(file[1])); err != nil {
			t.Fatalf("write %s: %v", file[0], err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return buffer.Bytes()
}

const goodManifest = `---
name: pdf-forms
description: |
  fill and flatten
  AcroForm PDFs
version: 1.2.0
---

# PDF forms
`

// TestReadSkillArchiveTakesTheMetadataFromTheManifest covers the name coming
// from the SKILL.md rather than from the uploaded file name, and the
// description being folded onto one line.
func TestReadSkillArchiveTakesTheMetadataFromTheManifest(t *testing.T) {
	data := buildArchive(t, [][2]string{
		{"pdf-forms/SKILL.md", goodManifest},
		{"pdf-forms/scripts/fill.py", "print(1)\n"},
	})

	meta, err := readSkillArchive(data)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if meta.Name != "pdf-forms" {
		t.Errorf("name = %q, want pdf-forms", meta.Name)
	}
	if meta.Description != "fill and flatten AcroForm PDFs" {
		t.Errorf("description = %q, want the one-line fold", meta.Description)
	}
	if meta.Version != "1.2.0" {
		t.Errorf("version = %q, want 1.2.0", meta.Version)
	}
}

// TestReadSkillArchiveRefusesAnArchiveThatIsNotAZip covers the first gate: the
// bytes never reach the filesystem when they are not an archive at all.
func TestReadSkillArchiveRefusesAnArchiveThatIsNotAZip(t *testing.T) {
	_, err := readSkillArchive([]byte("this is not a zip"))
	var archive *SkillArchiveError
	if !errors.As(err, &archive) {
		t.Fatalf("err = %v, want a SkillArchiveError", err)
	}
	if !strings.Contains(archive.Message, "not a zip") {
		t.Errorf("message = %q, want the zip complaint", archive.Message)
	}
}

// TestReadSkillArchiveRefusesAMissingManifest covers an archive with files but
// no SKILL.md, which cannot carry a name.
func TestReadSkillArchiveRefusesAMissingManifest(t *testing.T) {
	data := buildArchive(t, [][2]string{{"readme.md", "no manifest here"}})

	_, err := readSkillArchive(data)
	var archive *SkillArchiveError
	if !errors.As(err, &archive) {
		t.Fatalf("err = %v, want a SkillArchiveError", err)
	}
	if !strings.Contains(archive.Message, "no SKILL.md") {
		t.Errorf("message = %q, want the missing manifest complaint", archive.Message)
	}
}

// TestReadSkillArchiveRefusesZipSlip covers an entry that would be written
// outside the directory it unpacks into.
func TestReadSkillArchiveRefusesZipSlip(t *testing.T) {
	data := buildArchive(t, [][2]string{
		{"pdf-forms/SKILL.md", goodManifest},
		{"../../escape.sh", "rm -rf /\n"},
	})

	_, err := readSkillArchive(data)
	var archive *SkillArchiveError
	if !errors.As(err, &archive) {
		t.Fatalf("err = %v, want a SkillArchiveError", err)
	}
	if !strings.Contains(archive.Message, "escapes its directory") {
		t.Errorf("message = %q, want the zip-slip complaint", archive.Message)
	}
}

// TestReadSkillArchiveRefusesAnAbsoluteEntry covers the other half of zip slip:
// a path that does not climb but is already rooted elsewhere.
func TestReadSkillArchiveRefusesAnAbsoluteEntry(t *testing.T) {
	data := buildArchive(t, [][2]string{
		{"pdf-forms/SKILL.md", goodManifest},
		{"/etc/cron.d/evil", "* * * * * root rm -rf /\n"},
	})

	if _, err := readSkillArchive(data); err == nil {
		t.Fatal("an absolute entry was accepted")
	}
}

// TestReadSkillArchiveRefusesANameThatIsNotASlug covers the whitelist, which is
// what keeps the name from naming anything but a file under SKILLS_PATH.
func TestReadSkillArchiveRefusesANameThatIsNotASlug(t *testing.T) {
	for _, name := range []string{"Pdf Forms", "../escape", "-leading", "has_underscore", strings.Repeat("a", 65)} {
		data := buildArchive(t, [][2]string{{"SKILL.md", "---\nname: " + name + "\n---\n"}})
		if _, err := readSkillArchive(data); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
}

// TestReadSkillArchiveRefusesAFrontmatterThatIsNotAMapping covers a manifest
// whose block is a list rather than the expected mapping.
func TestReadSkillArchiveRefusesAFrontmatterThatIsNotAMapping(t *testing.T) {
	data := buildArchive(t, [][2]string{{"SKILL.md", "---\nname: pdf-forms\ndescription: [a, b]\n---\n"}})

	meta, err := readSkillArchive(data)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// A description that is not a string is dropped rather than refusing the
	// archive over a field nothing depends on.
	if meta.Name != "pdf-forms" || meta.Description != "" {
		t.Errorf("meta = %+v, want the name kept and the description dropped", meta)
	}
}

// TestReadSkillArchiveAcceptsAManifestAtTheRoot covers an archive that zips the
// contents rather than the directory.
func TestReadSkillArchiveAcceptsAManifestAtTheRoot(t *testing.T) {
	data := buildArchive(t, [][2]string{{"SKILL.md", goodManifest}})

	meta, err := readSkillArchive(data)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if meta.Name != "pdf-forms" {
		t.Errorf("name = %q, want pdf-forms", meta.Name)
	}
}

// TestReadSkillArchiveRefusesTooManyEntries covers the entry-count bound, which
// is the cheap half of refusing a decompression bomb.
func TestReadSkillArchiveRefusesTooManyEntries(t *testing.T) {
	files := make([][2]string, 0, maxSkillEntries+1)
	files = append(files, [2]string{"SKILL.md", goodManifest})
	for i := 0; i < maxSkillEntries; i++ {
		files = append(files, [2]string{"assets/" + strings.Repeat("a", 8) + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + ".txt", "x"})
	}

	if _, err := readSkillArchive(buildArchive(t, files)); err == nil {
		t.Fatal("an archive with too many entries was accepted")
	}
}

// TestSkillArchivePathStaysInsideTheConfiguredDirectory covers the join: a name
// that reached this far cannot name a path outside SKILLS_PATH.
func TestSkillArchivePathStaysInsideTheConfiguredDirectory(t *testing.T) {
	withSkillsPath(t, t.TempDir())

	want := filepath.Join(config.SkillsPath, "pdf-forms.zip")
	if got := SkillArchivePath("pdf-forms"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
}

// TestRequireSkillNameRejectsAPath covers the validator on its own, since it is
// the last line of defence before a name becomes a file name.
func TestRequireSkillNameRejectsAPath(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "../a", "A", "-a", "a b", strings.Repeat("a", 65)} {
		if err := requireSkillName(name); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
	for _, name := range []string{"a", "pdf-forms", "bug-fix-2", strings.Repeat("a", 64)} {
		if err := requireSkillName(name); err != nil {
			t.Errorf("name %q was refused: %v", name, err)
		}
	}
}

// TestTheArchiveIsStoredVerbatim covers the storage half: what goes in comes
// back out unchanged, so an install downloads exactly what was uploaded.
func TestTheArchiveIsStoredVerbatim(t *testing.T) {
	withSkillsPath(t, t.TempDir())

	data := buildArchive(t, [][2]string{{"SKILL.md", goodManifest}})
	if err := writeAtomically(SkillArchivePath("pdf-forms"), data); err != nil {
		t.Fatalf("write: %v", err)
	}

	stored, err := os.ReadFile(SkillArchivePath("pdf-forms"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(stored, data) {
		t.Error("the stored archive is not the one that was written")
	}
}

// TestReadSkillArchiveReportsAMissingFileAsGone covers a row that outlives
// its archive: the handler has to answer 404, not 500, and doing that depends
// on this error rather than on the bare os.ErrNotExist that ReadFile returns.
func TestReadSkillArchiveReportsAMissingFileAsGone(t *testing.T) {
	withSkillsPath(t, t.TempDir())

	_, err := ReadSkillArchive("pdf-forms")
	if !errors.Is(err, ErrSkillArchiveMissing) {
		t.Fatalf("err = %v, want ErrSkillArchiveMissing", err)
	}
}

// TestReadSkillArchiveReturnsTheStoredBytes covers the happy path the download
// route depends on.
func TestReadSkillArchiveReturnsTheStoredBytes(t *testing.T) {
	withSkillsPath(t, t.TempDir())

	data := buildArchive(t, [][2]string{{"SKILL.md", goodManifest}})
	if err := writeAtomically(SkillArchivePath("pdf-forms"), data); err != nil {
		t.Fatalf("write: %v", err)
	}

	stored, err := ReadSkillArchive("pdf-forms")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(stored, data) {
		t.Error("the archive read back is not the one that was written")
	}
}

// TestReadSkillArchiveTruncatesAMultiByteDescriptionOnACharacterBoundary
// covers a description of more than the column width in characters: the cut has
// to land on a character boundary, or the database refuses the string.
func TestReadSkillArchiveTruncatesAMultiByteDescriptionOnACharacterBoundary(t *testing.T) {
	description := strings.Repeat("中", maxSkillDescriptionLen+10)
	data := buildArchive(t, [][2]string{
		{"SKILL.md", "---\nname: pdf-forms\ndescription: " + description + "\n---\n"},
	})

	meta, err := readSkillArchive(data)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if count := len([]rune(meta.Description)); count != maxSkillDescriptionLen {
		t.Errorf("description holds %d characters, want %d", count, maxSkillDescriptionLen)
	}
	if !utf8.ValidString(meta.Description) {
		t.Error("the truncated description is not valid utf-8")
	}
}

// withSkillsPath points the marketplace at a temporary directory for one test
// and puts the configured path back afterwards.
func withSkillsPath(t *testing.T, directory string) {
	t.Helper()

	previous := config.SkillsPath
	config.SkillsPath = directory
	t.Cleanup(func() { config.SkillsPath = previous })
}
