package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
