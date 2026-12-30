// SPDX-License-Identifier: AGPL-3.0-only

package e2e

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	e2eImageEnv            = "SYNTHKIT_E2E_IMAGE"
	e2eReceiverImageEnv    = "SYNTHKIT_E2E_RECEIVER_IMAGE"
	e2eExpectedRevisionEnv = "SYNTHKIT_E2E_EXPECTED_REVISION"
	e2eRevisionLabel       = "org.opencontainers.image.revision"
)

var e2eRevisionRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

type e2eImageSpec struct {
	Ref              string
	Repo             string
	Tag              string
	ExpectedRevision string
	Prebuilt         bool
}

func resolveE2EImageSpec(envName, rawRef, rawExpectedRevision string) (e2eImageSpec, error) {
	ref := strings.TrimSpace(rawRef)
	expectedRev := strings.TrimSpace(rawExpectedRevision)

	if expectedRev != "" {
		if !e2eRevisionRE.MatchString(expectedRev) {
			return e2eImageSpec{}, fmt.Errorf("%s must be a 40-hex lowercase commit SHA, got %q", e2eExpectedRevisionEnv, expectedRev)
		}
		if ref == "" {
			return e2eImageSpec{}, fmt.Errorf("%s is set (%s) but %s is empty; refusing to fall back to a local rebuild", e2eExpectedRevisionEnv, expectedRev, envName)
		}
	}

	if ref == "" {
		return e2eImageSpec{}, nil
	}

	repo, tag, err := splitE2EImageRef(ref)
	if err != nil {
		return e2eImageSpec{}, fmt.Errorf("%s: %w", envName, err)
	}
	if expectedRev != "" && tag != expectedRev {
		return e2eImageSpec{}, fmt.Errorf("%s tag %q does not match %s %q", envName, tag, e2eExpectedRevisionEnv, expectedRev)
	}

	return e2eImageSpec{
		Ref:              ref,
		Repo:             repo,
		Tag:              tag,
		ExpectedRevision: expectedRev,
		Prebuilt:         true,
	}, nil
}

func splitE2EImageRef(ref string) (repo, tag string, err error) {
	if strings.ContainsAny(ref, " \t\r\n") {
		return "", "", fmt.Errorf("image reference %q must not contain whitespace", ref)
	}
	if strings.Contains(ref, "@") {
		return "", "", fmt.Errorf("image reference %q must use repository:tag format", ref)
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon <= lastSlash || lastColon == 0 || lastColon == len(ref)-1 {
		return "", "", fmt.Errorf("image reference %q must include a non-empty repository and tag", ref)
	}
	repo = ref[:lastColon]
	tag = ref[lastColon+1:]
	if repo == "" || tag == "" {
		return "", "", fmt.Errorf("image reference %q must include a non-empty repository and tag", ref)
	}
	return repo, tag, nil
}

func verifyE2EImageRevision(ref, gotRevision, expectedRevision string) error {
	if expectedRevision == "" {
		return nil
	}
	got := strings.TrimSpace(gotRevision)
	if got != expectedRevision {
		return fmt.Errorf("image %q label %s = %q, want %q", ref, e2eRevisionLabel, got, expectedRevision)
	}
	return nil
}

func localE2EImageTag(headSHA string, dirty bool) string {
	sha := strings.TrimSpace(headSHA)
	if !e2eRevisionRE.MatchString(sha) {
		return "local"
	}
	if dirty {
		return sha + "-dirty"
	}
	return sha
}
