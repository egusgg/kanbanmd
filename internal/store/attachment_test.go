package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var testAttachmentNameRe = regexp.MustCompile(`^[A-Z0-9]{6}\.[a-z0-9]+$`)

func TestSaveAttachmentRoundTrip(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if s.AttachmentsDir() != filepath.Join(s.Dir(), "attachments") {
		t.Errorf("AttachmentsDir = %q, want %q", s.AttachmentsDir(), filepath.Join(s.Dir(), "attachments"))
	}

	data := []byte("\x89PNG fake image bytes")
	name, err := s.SaveAttachment(".png", data)
	if err != nil {
		t.Fatalf("SaveAttachment: %v", err)
	}
	// The attachments dir is created lazily on first save.
	if st, err := os.Stat(s.AttachmentsDir()); err != nil || !st.IsDir() {
		t.Fatalf("SaveAttachment should create the attachments dir: stat err %v", err)
	}
	if !testAttachmentNameRe.MatchString(name) {
		t.Errorf("generated name %q does not match ^[A-Z0-9]{6}\\.[a-z0-9]+$", name)
	}
	got, err := os.ReadFile(filepath.Join(s.AttachmentsDir(), name))
	if err != nil {
		t.Fatalf("saved attachment not readable: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("saved content mismatch: got %q, want %q", got, data)
	}
}

func TestAttachmentExtSanitization(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".PNG", ""} {
		name, err := s.SaveAttachment(ext, []byte("x"))
		if err != nil {
			t.Fatalf("SaveAttachment(ext=%q): %v", ext, err)
		}
		if !strings.HasSuffix(name, ".png") {
			t.Errorf("ext %q should end up as .png: got %q", ext, name)
		}
		if !testAttachmentNameRe.MatchString(name) {
			t.Errorf("generated name %q does not match expected pattern", name)
		}
	}
}

func TestDeleteAttachmentIfUnreferenced(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name, err := s.SaveAttachment(".png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.AttachmentsDir(), name)

	card, err := s.CreateCard("Todo", "Screenshot")
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}
	body := "Here it is: ![shot](" + name + ")"
	if _, err := s.UpdateCard(card.ID, nil, nil, &body); err != nil {
		t.Fatalf("UpdateCard: %v", err)
	}

	// Referenced: delete must be refused and the file kept.
	deleted, err := s.DeleteAttachmentIfUnreferenced(name)
	if err != nil {
		t.Fatalf("DeleteAttachmentIfUnreferenced (referenced): %v", err)
	}
	if deleted {
		t.Error("referenced attachment should not be deleted")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("referenced attachment should still exist: %v", err)
	}

	// Drop the reference from the body, then delete.
	noRef := "no image here"
	if _, err := s.UpdateCard(card.ID, nil, nil, &noRef); err != nil {
		t.Fatalf("UpdateCard: %v", err)
	}
	deleted, err = s.DeleteAttachmentIfUnreferenced(name)
	if err != nil {
		t.Fatalf("DeleteAttachmentIfUnreferenced (unreferenced): %v", err)
	}
	if !deleted {
		t.Error("unreferenced attachment should be deleted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("attachment should be gone, stat err: %v", err)
	}

	// Deleting again tolerates the missing file.
	deleted, err = s.DeleteAttachmentIfUnreferenced(name)
	if err != nil {
		t.Fatalf("DeleteAttachmentIfUnreferenced (already gone): %v", err)
	}
	if deleted {
		t.Error("second delete should report false")
	}
}

func TestDeleteAttachmentMissing(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAttachment("ZZZZZZ.png"); err != nil {
		t.Errorf("DeleteAttachment on missing file: %v", err)
	}
}

func TestDeleteAttachmentRejectsInvalidNames(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A decoy where a traversal name would land if validation were skipped.
	decoy := filepath.Join(s.Dir(), "evil")
	if err := os.WriteFile(decoy, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../evil", "AAAAAA.png/../evil", "not-an-id.png", ""} {
		deleted, err := s.DeleteAttachmentIfUnreferenced(name)
		if err == nil || deleted {
			t.Errorf("DeleteAttachmentIfUnreferenced(%q): got (%v, %v), want an error", name, deleted, err)
		}
		if err := s.DeleteAttachment(name); err == nil {
			t.Errorf("DeleteAttachment(%q): expected an error", name)
		}
	}
	if _, err := os.Stat(decoy); err != nil {
		t.Errorf("decoy file should be untouched: %v", err)
	}
}

func TestUnreferencedCheckScansCardFilesOnDisk(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.AttachmentsDir(), name)

	// An externally written card file references it; the store hasn't
	// loaded the card.
	cardFile := filepath.Join(s.Dir(), "cards", "AAAAAA-external.md")
	if err := os.WriteFile(cardFile, []byte("---\ntitle: External\n---\n![](attachments/"+name+")\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	deleted, err := s.DeleteAttachmentIfUnreferenced(name)
	if err != nil {
		t.Fatalf("DeleteAttachmentIfUnreferenced: %v", err)
	}
	if deleted {
		t.Error("attachment referenced by an on-disk card file must not be deleted")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("attachment should still exist: %v", err)
	}

	// Once the referencing file is gone, the attachment can be deleted.
	if err := os.Remove(cardFile); err != nil {
		t.Fatal(err)
	}
	deleted, err = s.DeleteAttachmentIfUnreferenced(name)
	if err != nil {
		t.Fatalf("DeleteAttachmentIfUnreferenced: %v", err)
	}
	if !deleted {
		t.Error("unreferenced attachment should be deleted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("attachment should be gone, stat err: %v", err)
	}
}

func TestUnreferencedCheckTreatsUnreadableCardAsReferencing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read files regardless of permissions")
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.AttachmentsDir(), name)

	cardFile := filepath.Join(s.Dir(), "cards", "BBBBBB-private.md")
	if err := os.WriteFile(cardFile, []byte("![](attachments/"+name+")\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cardFile, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(cardFile, 0o644) })

	deleted, err := s.DeleteAttachmentIfUnreferenced(name)
	if err != nil {
		t.Fatalf("DeleteAttachmentIfUnreferenced: %v", err)
	}
	if deleted {
		t.Error("attachment must be kept while a card file is unreadable")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("attachment should still exist: %v", err)
	}
}

func TestDeleteColumnCleansUpAttachments(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	todoOnly, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}

	todo, err := s.CreateCard("Todo", "Has shared + private image")
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}
	todoBody := "![](attachments/" + shared + ") and ![](attachments/" + todoOnly + ")"
	if _, err := s.UpdateCard(todo.ID, nil, nil, &todoBody); err != nil {
		t.Fatalf("UpdateCard: %v", err)
	}
	doing, err := s.CreateCard("Doing", "Has shared image")
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}
	doingBody := "![](attachments/" + shared + ")"
	if _, err := s.UpdateCard(doing.ID, nil, nil, &doingBody); err != nil {
		t.Fatalf("UpdateCard: %v", err)
	}

	// Deleting the column removes its private attachment but keeps the one
	// still referenced by another column's card.
	if err := s.DeleteColumn("Todo"); err != nil {
		t.Fatalf("DeleteColumn: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AttachmentsDir(), todoOnly)); !os.IsNotExist(err) {
		t.Errorf("attachment only referenced by the deleted column should be gone, stat err: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AttachmentsDir(), shared)); err != nil {
		t.Errorf("attachment shared with another column should be kept: %v", err)
	}

	// Once the last referencing column is gone too, the shared file goes.
	if err := s.DeleteColumn("Doing"); err != nil {
		t.Fatalf("DeleteColumn: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AttachmentsDir(), shared)); !os.IsNotExist(err) {
		t.Errorf("shared attachment should be gone after both columns were deleted, stat err: %v", err)
	}
}

func TestOpenToleratesReadOnlyDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to read-only dirs")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "cards"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "board.md"), []byte("# Board\n\n## Todo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open on a read-only board dir: %v", err)
	}
	// Saving cannot work either, and its error propagates.
	if _, err := s.SaveAttachment("png", []byte("x")); err == nil {
		t.Error("SaveAttachment in a read-only dir should fail")
	}
}

// backdateAttachment pushes mtime past the sweep's grace window so reference
// logic, not freshness, decides the file's fate.
func backdateAttachment(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatalf("Chtimes(%q): %v", path, err)
	}
}

func TestSweepRemovesOldOrphansOnReload(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	savedPath := filepath.Join(s.AttachmentsDir(), saved)
	direct := filepath.Join(s.AttachmentsDir(), "CCCCCC.png") // orphan written directly
	if err := os.WriteFile(direct, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	backdateAttachment(t, savedPath)
	backdateAttachment(t, direct)

	if err := s.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	for _, path := range []string{savedPath, direct} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("backdated orphan %s should be swept, stat err: %v", path, err)
		}
	}
}

func TestSweepKeepsReferencedOnReload(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inMem, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	substr, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.CreateCard("Todo", "Screenshot")
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}
	// One markdown ref, one plain-text mention (substring match must count).
	body := "![](attachments/" + inMem + ") and a plain mention of " + substr
	if _, err := s.UpdateCard(card.ID, nil, nil, &body); err != nil {
		t.Fatalf("UpdateCard: %v", err)
	}
	// Referenced only by an externally written card file.
	onDisk, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	onDiskPath := filepath.Join(s.AttachmentsDir(), onDisk)
	cardFile := filepath.Join(s.Dir(), "cards", "DDDDDD-external.md")
	if err := os.WriteFile(cardFile, []byte("---\ntitle: External\n---\n![](attachments/"+onDisk+")\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backdateAttachment(t, filepath.Join(s.AttachmentsDir(), inMem))
	backdateAttachment(t, filepath.Join(s.AttachmentsDir(), substr))
	backdateAttachment(t, onDiskPath)

	if err := s.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	for _, path := range []string{filepath.Join(s.AttachmentsDir(), inMem), filepath.Join(s.AttachmentsDir(), substr), onDiskPath} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("referenced attachment %s should survive the sweep, stat err: %v", path, err)
		}
	}

	// Sweep without reloading: this ref exists only on disk.
	diskOnly, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	diskOnlyPath := filepath.Join(s.AttachmentsDir(), diskOnly)
	backdateAttachment(t, diskOnlyPath)
	extFile := filepath.Join(s.Dir(), "cards", "EEEEEE-external.md")
	if err := os.WriteFile(extFile, []byte("---\ntitle: External\n---\n![](attachments/"+diskOnly+")\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.sweepOrphansLocked()
	s.mu.Unlock()
	if _, err := os.Stat(diskOnlyPath); err != nil {
		t.Errorf("attachment referenced only on disk should survive the sweep, stat err: %v", err)
	}
}

func TestSweepKeepsNonMatchingNames(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	notesPath := filepath.Join(s.AttachmentsDir(), "notes.txt")
	if err := os.WriteFile(notesPath, []byte("user notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	bakPath := filepath.Join(s.AttachmentsDir(), orphan+".bak")
	if err := os.WriteFile(bakPath, []byte("backup copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	backdateAttachment(t, filepath.Join(s.AttachmentsDir(), orphan))
	backdateAttachment(t, notesPath)
	backdateAttachment(t, bakPath)

	if err := s.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.AttachmentsDir(), orphan)); !os.IsNotExist(err) {
		t.Errorf("backdated orphan should be swept, stat err: %v", err)
	}
	got, err := os.ReadFile(notesPath)
	if err != nil || string(got) != "user notes" {
		t.Errorf("notes.txt must be untouched (not matching <ID>.<ext>): got %q, err %v", got, err)
	}
	got, err = os.ReadFile(bakPath)
	if err != nil || string(got) != "backup copy" {
		t.Errorf("<ID>.png.bak must be untouched: got %q, err %v", got, err)
	}
}

func TestSweepGraceWindowKeepsFreshOrphans(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Upload race: the reload lands before the referencing body is saved.
	fresh, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	freshPath := filepath.Join(s.AttachmentsDir(), fresh)
	if err := s.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Errorf("freshly saved attachment must survive the 60s grace window, stat err: %v", err)
	}
}

func TestSweepKeepsAttachmentWhenCardFileUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read files regardless of permissions")
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	att, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	attPath := filepath.Join(s.AttachmentsDir(), att)
	backdateAttachment(t, attPath)

	cardFile := filepath.Join(s.Dir(), "cards", "FFFFFF-private.md")
	if err := os.WriteFile(cardFile, []byte("---\ntitle: Private\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cardFile, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(cardFile, 0o644) })

	if err := s.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if _, err := os.Stat(attPath); err != nil {
		t.Errorf("attachment must be kept while a card file is unreadable, stat err: %v", err)
	}
}

func TestSweepKeepsAllWhenCardsDirUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read dirs regardless of permissions")
	}
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	att, err := s.SaveAttachment("png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	attPath := filepath.Join(s.AttachmentsDir(), att)
	backdateAttachment(t, attPath)

	cardsDir := filepath.Join(s.Dir(), "cards")
	if err := os.Chmod(cardsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(cardsDir, 0o755) })

	// ReadDir failure counts as referenced; Reload itself would error here,
	// so sweep directly.
	s.mu.Lock()
	s.sweepOrphansLocked()
	s.mu.Unlock()
	if _, err := os.Stat(attPath); err != nil {
		t.Errorf("attachment must be kept while cards/ is unreadable, stat err: %v", err)
	}
}
