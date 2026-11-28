package agent

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReadAgentOutputFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	regular := filepath.Join(dir, "result.json")
	if err := os.WriteFile(regular, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := readAgentOutputFile(regular); err != nil || got != "{}" {
		t.Fatalf("readAgentOutputFile() = %q, %v", got, err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{link, fifo, dir} {
		if _, err := readAgentOutputFile(name); err == nil {
			t.Errorf("accepted non-regular output %s", name)
		}
	}
}
