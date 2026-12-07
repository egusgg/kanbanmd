package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// crockfordID is the character class of a 6-char Crockford base32 NewID.
const crockfordID = `[0-9A-HJKMNP-TV-Z]{6}`

var (
	// attachmentNameRe validates a safe attachment filename (<ID>.<ext>).
	attachmentNameRe = regexp.MustCompile(`^` + crockfordID + `\.[a-z0-9]+$`)
	// attachmentRefRe extracts ![alt](attachments/<ID>.<ext>) refs from bodies.
	attachmentRefRe = regexp.MustCompile(`!\[[^\]]*\]\(attachments/(` + crockfordID + `\.[a-z0-9]+)\)`)
)

// attachmentRefs returns the attachment filenames referenced by a card body.
func attachmentRefs(body string) []string {
	var names []string
	for _, m := range attachmentRefRe.FindAllStringSubmatch(body, -1) {
		names = append(names, m[1])
	}
	return names
}

// sanitizeExt strips the dot, lowercases, keeps [a-z0-9], defaults to "png".
func sanitizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	var b strings.Builder
	for _, r := range ext {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "png"
	}
	return b.String()
}

// SaveAttachment writes data under a fresh <ID>.<ext> name and returns it.
// The dir is created lazily so Open tolerates read-only board directories.
func (s *Store) SaveAttachment(ext string, data []byte) (string, error) {
	if err := os.MkdirAll(s.attachmentsDir, 0o755); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := NewID() + "." + sanitizeExt(ext)
	if err := WriteAtomic(filepath.Join(s.attachmentsDir, name), data); err != nil {
		return "", err
	}
	return name, nil
}

// DeleteAttachmentIfUnreferenced removes the file only when no card body —
// in memory or on disk — mentions its name. A missing file is (false, nil).
func (s *Store) DeleteAttachmentIfUnreferenced(name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteAttachmentIfUnreferencedLocked(name)
}

func (s *Store) deleteAttachmentIfUnreferencedLocked(name string) (bool, error) {
	if !attachmentNameRe.MatchString(name) {
		return false, fmt.Errorf("invalid attachment name %q", name)
	}
	if s.attachmentReferencedLocked(name) {
		return false, nil
	}
	return s.removeAttachmentLocked(name)
}

// attachmentReferencedLocked reports whether any card references name. Disk
// files are scanned too because external edits may not be loaded yet;
// unreadable data counts as referenced.
func (s *Store) attachmentReferencedLocked(name string) bool {
	for _, c := range s.cards {
		if strings.Contains(c.Body, name) {
			return true
		}
	}
	entries, err := os.ReadDir(s.cardsDir)
	if err != nil {
		return true
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.cardsDir, e.Name()))
		if err != nil {
			return true
		}
		if bytes.Contains(data, []byte(name)) {
			return true
		}
	}
	return false
}

// cleanupAttachmentsLocked best-effort deletes the refs' attachments after
// their cards are gone. Requires s.mu held; errors never fail the delete.
func (s *Store) cleanupAttachmentsLocked(refs []string) {
	for _, name := range refs {
		_, _ = s.deleteAttachmentIfUnreferencedLocked(name)
	}
}

// orphanSweepGrace keeps a fresh upload out of the sweep: the card body
// referencing it is saved only after the upload, and a reload may land
// in between.
const orphanSweepGrace = 60 * time.Second

// sweepOrphansLocked removes attachment files no card references. Called
// from reloadLocked with the write lock held. Non-matching names are never
// touched, unreadable card data counts as referenced, and errors are
// ignored — the sweep never fails the reload.
func (s *Store) sweepOrphansLocked() {
	entries, err := os.ReadDir(s.attachmentsDir)
	if err != nil {
		return // no attachments dir: nothing to sweep
	}
	var candidates []string
	for _, e := range entries {
		if !attachmentNameRe.MatchString(e.Name()) {
			continue
		}
		candidates = append(candidates, e.Name())
	}
	if len(candidates) == 0 {
		return
	}
	referenced := s.referencedAttachmentNamesLocked(candidates)
	cutoff := time.Now().Add(-orphanSweepGrace)
	for _, e := range entries {
		name := e.Name()
		if !attachmentNameRe.MatchString(name) || referenced[name] {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue // unknown state: keep the file
		}
		if info.ModTime().After(cutoff) {
			continue // fresh upload, its reference may not be saved yet
		}
		_ = os.Remove(filepath.Join(s.attachmentsDir, name))
	}
}

// referencedAttachmentNamesLocked reports which candidates any card body
// mentions, in memory or in the .md files on disk (the cards dir is read
// once). Matching is at least as loose as attachmentReferencedLocked —
// substring and regex both count — and unreadable card data marks every
// candidate referenced.
func (s *Store) referencedAttachmentNamesLocked(candidates []string) map[string]bool {
	referenced := make(map[string]bool)
	markAll := func() {
		for _, name := range candidates {
			referenced[name] = true
		}
	}
	for _, c := range s.cards {
		for _, name := range candidates {
			if strings.Contains(c.Body, name) {
				referenced[name] = true
			}
		}
	}
	entries, err := os.ReadDir(s.cardsDir)
	if err != nil {
		markAll()
		return referenced
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.cardsDir, e.Name()))
		if err != nil {
			markAll()
			return referenced
		}
		for _, m := range attachmentRefRe.FindAllStringSubmatch(string(data), -1) {
			referenced[m[1]] = true
		}
		for _, name := range candidates {
			if bytes.Contains(data, []byte(name)) {
				referenced[name] = true
			}
		}
	}
	return referenced
}

// DeleteAttachment removes the attachment file, tolerating a missing file.
func (s *Store) DeleteAttachment(name string) error {
	if !attachmentNameRe.MatchString(name) {
		return fmt.Errorf("invalid attachment name %q", name)
	}
	_, err := s.removeAttachmentLocked(name)
	return err
}

// removeAttachmentLocked deletes the file; a missing file is (false, nil).
func (s *Store) removeAttachmentLocked(name string) (bool, error) {
	err := os.Remove(filepath.Join(s.attachmentsDir, name))
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}
