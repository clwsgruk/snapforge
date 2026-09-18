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
		writeFileErr := os.WriteFile(path, []byte("fixture"), 0o600)
		if writeFileErr != nil {
			t.Fatalf("write output fixture: %v", writeFileErr)
		}
	}

	link := filepath.Join(directory, "linked.log")

	symlinkErr := os.Symlink(external, link)
	if symlinkErr != nil {
		t.Fatalf("create malicious output symlink: %v", symlinkErr)
	}

	fifo := filepath.Join(directory, "fifo.log")

	mkfifoErr := syscall.Mkfifo(fifo, 0o600)
	if mkfifoErr != nil {
		t.Fatalf("create FIFO fixture: %v", mkfifoErr)
	}

	parentLink := filepath.Join(directory, "escape")

	symlinkErr2 := os.Symlink(outside, parentLink)
	if symlinkErr2 != nil {
		t.Fatalf("create escaping directory: %v", symlinkErr2)
	}

	for _, path := range []string{external, link, fifo, directory, filepath.Join(parentLink, "private.txt")} {
		file, err := openArtifactOutput(directory, path)
		if err == nil {
			closeCloseErr := file.Close()
			if closeCloseErr != nil {
				t.Errorf("close unexpected artifact output: %v", closeCloseErr)
			}

			t.Errorf("openArtifactOutput(%q) accepted unsafe output", path)
		}
	}

	file, err := openArtifactOutput(directory, regular)
	if err != nil {
		t.Fatalf("read trusted regular output: %v", err)
	}

	closeErr2 := file.Close()
	if closeErr2 != nil {
		t.Fatalf("close regular output: %v", closeErr2)
	}
}

func TestValidationOutputRejectsAgentControlledDirectory(t *testing.T) {
	directory, outside := t.TempDir(), t.TempDir()

	symlinkErr := os.Symlink(outside, filepath.Join(directory, "validation"))
	if symlinkErr != nil {
		t.Fatalf("create validation symlink: %v", symlinkErr)
	}

	_, prepareValidationOutputErr := prepareValidationOutput(directory)
	if prepareValidationOutputErr == nil {
		t.Fatal("validation accepted an escaping output directory")
	}

	fresh := t.TempDir()

	prepareValidationOutputPath, prepareValidationOutputErr2 := prepareValidationOutput(fresh)
	if prepareValidationOutputErr2 != nil || prepareValidationOutputPath != filepath.Join(fresh, "validation") {
		t.Fatalf("prepare safe validation output=%q err=%v", prepareValidationOutputPath, prepareValidationOutputErr2)
	}
}

func TestValidationOutputRestoresSharedPermissions(t *testing.T) {
	for _, existing := range []bool{false, true} {
		directory := t.TempDir()

		path := filepath.Join(directory, "validation")
		if existing {
			mkdirErr := os.Mkdir(path, 0o750)
			if mkdirErr != nil {
				t.Fatalf("seed directory without group write access: %v", mkdirErr)
			}
		}

		_, prepareValidationOutputErr := prepareValidationOutput(directory)
		if prepareValidationOutputErr != nil {
			t.Fatalf("prepare validation output: %v", prepareValidationOutputErr)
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
