// SPDX-License-Identifier: AGPL-3.0-only

package e2e

import (
	"strings"
	"testing"
)

func TestResolveE2EImageSpec(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	const otherSHA = "fedcba9876543210fedcba9876543210fedcba98"

	t.Run("unset allows local single build", func(t *testing.T) {
		spec, err := resolveE2EImageSpec(e2eImageEnv, "", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if spec.Prebuilt || spec.Ref != "" {
			t.Fatalf("want empty non-prebuilt spec, got %+v", spec)
		}
	})

	t.Run("commit-tagged prebuilt ref matches expected revision", func(t *testing.T) {
		spec, err := resolveE2EImageSpec(e2eImageEnv, "synthkit-e2e:"+sha, sha)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !spec.Prebuilt || spec.Repo != "synthkit-e2e" || spec.Tag != sha || spec.ExpectedRevision != sha {
			t.Fatalf("unexpected spec: %+v", spec)
		}
	})

	t.Run("registry with port splits repo and tag", func(t *testing.T) {
		ref := "localhost:5000/synthkit-e2e:" + sha
		spec, err := resolveE2EImageSpec(e2eImageEnv, ref, sha)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if spec.Repo != "localhost:5000/synthkit-e2e" || spec.Tag != sha {
			t.Fatalf("got repo=%q tag=%q", spec.Repo, spec.Tag)
		}
	})

	t.Run("prebuilt ref without expected revision succeeds", func(t *testing.T) {
		spec, err := resolveE2EImageSpec(e2eReceiverImageEnv, "synthkit-e2e-receiver:local", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !spec.Prebuilt || spec.Repo != "synthkit-e2e-receiver" || spec.Tag != "local" {
			t.Fatalf("unexpected spec: %+v", spec)
		}
	})

	for _, tc := range []struct {
		name        string
		ref         string
		expectedRev string
		wantErr     string
	}{
		{"expected revision without image fails closed", "", sha, "empty"},
		{"invalid expected revision length", "synthkit-e2e:abc", "abc", "40-hex"},
		{"uppercase expected revision", "synthkit-e2e:" + strings.ToUpper(sha), strings.ToUpper(sha), "40-hex"},
		{"tag mismatch against expected revision", "synthkit-e2e:" + otherSHA, sha, "does not match"},
		{"missing tag", "synthkit-e2e", "", "repository and tag"},
		{"empty tag", "synthkit-e2e:", "", "repository and tag"},
		{"registry port without tag", "localhost:5000/synthkit-e2e", "", "repository and tag"},
		{"whitespace in ref", "synthkit-e2e:local extra", "", "whitespace"},
		{"digest ref rejected", "synthkit-e2e@sha256:" + strings.Repeat("a", 64), "", "repository:tag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveE2EImageSpec(e2eImageEnv, tc.ref, tc.expectedRev)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestVerifyE2EImageRevision(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"

	if err := verifyE2EImageRevision("synthkit-e2e:"+sha, sha+"\n", sha); err != nil {
		t.Fatalf("exact match failed: %v", err)
	}
	if err := verifyE2EImageRevision("synthkit-e2e:local", "", ""); err != nil {
		t.Fatalf("empty expected revision failed: %v", err)
	}
	if err := verifyE2EImageRevision("synthkit-e2e:"+sha, "", sha); err == nil {
		t.Fatal("missing revision label should fail")
	}
	if err := verifyE2EImageRevision("synthkit-e2e:"+sha, "deadbeef", sha); err == nil {
		t.Fatal("mismatched revision label should fail")
	}
}

func TestLocalE2EImageTag(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"

	if got := localE2EImageTag(sha+"\n", false); got != sha {
		t.Fatalf("clean HEAD tag = %q, want %q", got, sha)
	}
	if got := localE2EImageTag(sha, true); got != sha+"-dirty" {
		t.Fatalf("dirty HEAD tag = %q, want %q", got, sha+"-dirty")
	}
	if got := localE2EImageTag("", false); got != "local" {
		t.Fatalf("empty HEAD tag = %q, want local", got)
	}
}
