// SPDX-License-Identifier: AGPL-3.0-only

package bpsource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveUploadStaysInsideStagingDir(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	if err := os.MkdirAll(filepath.Join(data, customDir), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "keep.yaml")
	if err := os.WriteFile(outside, []byte("name: keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Options{DataDir: data})
	for _, name := range []string{"ns//../../../keep", "ns/../../../keep", "ns/sub/bp", "ns/"} {
		if err := m.RemoveUpload(name); err == nil {
			t.Errorf("RemoveUpload(%q) = nil, want error", name)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("file outside the staging dir: %v", err)
	}
}
