package maintenance

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestArtifactOutputRejectsUntrustedPaths(t *testing.T) {
	directory, outside := t.TempDir(), t.TempDir()
	regular, external := filepath.Join(directory, "execution.log"), filepath.Join(outside, "private.txt")
	for _, path := range []string{regular, external} {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatalf("write output fixture: %v", err)
		}
	}
	link := filepath.Join(directory, "linked.log")
	if err := os.Symlink(external, link); err != nil {
		t.Fatalf("create malicious output symlink: %v", err)
	}
	fifo := filepath.Join(directory, "fifo.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("create FIFO fixture: %v", err)
	}
	parentLink := filepath.Join(directory, "escape")
	if err := os.Symlink(outside, parentLink); err != nil {
		t.Fatalf("create escaping directory: %v", err)
	}
	for _, path := range []string{external, link, fifo, directory, filepath.Join(parentLink, "private.txt")} {
		file, err := openArtifactOutput(directory, path)
		if err == nil {
			if closeErr := file.Close(); closeErr != nil {
				t.Errorf("close unexpected artifact output: %v", closeErr)
			}
			t.Errorf("openArtifactOutput(%q) accepted unsafe output", path)
		}
	}
	file, err := openArtifactOutput(directory, regular)
	if err != nil {
		t.Fatalf("read trusted regular output: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close regular output: %v", err)
	}
}

func TestValidationOutputRejectsAgentControlledDirectory(t *testing.T) {
	directory, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(directory, "validation")); err != nil {
		t.Fatalf("create validation symlink: %v", err)
	}
	if _, err := prepareValidationOutput(directory); err == nil {
		t.Fatal("validation accepted an escaping output directory")
	}
	fresh := t.TempDir()
	if path, err := prepareValidationOutput(fresh); err != nil || path != filepath.Join(fresh, "validation") {
		t.Fatalf("prepare safe validation output=%q err=%v", path, err)
	}
}

func TestValidationOutputRestoresSharedPermissions(t *testing.T) {
	for _, existing := range []bool{false, true} {
		directory := t.TempDir()
		path := filepath.Join(directory, "validation")
		if existing {
			if err := os.Mkdir(path, 0o750); err != nil {
				t.Fatalf("seed directory without group write access: %v", err)
			}
		}
		if _, err := prepareValidationOutput(directory); err != nil {
			t.Fatalf("prepare validation output: %v", err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat validation output: %v", err)
		}
		if info.Mode().Perm() != 0o770 || info.Mode()&os.ModeSetgid == 0 {
			t.Fatalf("validation output mode=%v, want setgid 0770", info.Mode())
		}
	}
}
