// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type e2eImageOnce struct {
	once sync.Once
	spec e2eImageSpec
	err  error
}

var (
	synthkitImageOnce e2eImageOnce
	receiverImageOnce e2eImageOnce
)

func e2eSynthkitImage(t *testing.T, _ context.Context) e2eImageSpec {
	t.Helper()
	return synthkitImageOnce.get(t, e2eImageEnv, "synthkit-e2e", "Dockerfile", true)
}

func e2eReceiverImage(t *testing.T, _ context.Context) e2eImageSpec {
	t.Helper()
	return receiverImageOnce.get(t, e2eReceiverImageEnv, "synthkit-e2e-receiver", "e2e/receiver/Dockerfile", false)
}

func (s *e2eImageOnce) get(t *testing.T, envName, defaultRepo, dockerfile string, passRevisionArg bool) e2eImageSpec {
	t.Helper()
	s.once.Do(func() {
		s.spec, s.err = prepareE2EImage(envName, defaultRepo, dockerfile, passRevisionArg)
	})
	if s.err != nil {
		t.Fatalf("prepare %s image: %v", defaultRepo, s.err)
	}
	t.Logf("using %s image %s (prebuilt=%v)", defaultRepo, s.spec.Ref, s.spec.Prebuilt)
	return s.spec
}

func prepareE2EImage(envName, defaultRepo, dockerfile string, passRevisionArg bool) (e2eImageSpec, error) {
	spec, err := resolveE2EImageSpec(envName, os.Getenv(envName), os.Getenv(e2eExpectedRevisionEnv))
	if err != nil {
		return e2eImageSpec{}, err
	}
	if spec.Prebuilt {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", `{{index .Config.Labels "`+e2eRevisionLabel+`"}}`, spec.Ref)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return e2eImageSpec{}, fmt.Errorf("prebuilt image %q is not present locally: %v\n%s", spec.Ref, err, out)
		}
		if err := verifyE2EImageRevision(spec.Ref, string(out), spec.ExpectedRevision); err != nil {
			return e2eImageSpec{}, err
		}
		return spec, nil
	}

	repoRoot, err := filepath.Abs("..")
	if err != nil {
		return e2eImageSpec{}, fmt.Errorf("resolve repository root: %w", err)
	}
	headSHA, dirty := gitLocalHead(repoRoot)
	tag := localE2EImageTag(headSHA, dirty)
	ref := defaultRepo + ":" + tag
	revision := headSHA
	if revision == "" {
		revision = "local"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	args := []string{
		"build",
		"-t", ref,
		"-f", filepath.Join(repoRoot, dockerfile),
		"--label", e2eRevisionLabel + "=" + revision,
	}
	if passRevisionArg {
		args = append(args, "--build-arg", "REVISION="+revision)
	}
	args = append(args, repoRoot)

	cmd := exec.CommandContext(ctx, "docker", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return e2eImageSpec{}, fmt.Errorf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return e2eImageSpec{
		Ref:              ref,
		Repo:             defaultRepo,
		Tag:              tag,
		ExpectedRevision: revision,
		Prebuilt:         false,
	}, nil
}

func gitLocalHead(repoRoot string) (sha string, dirty bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repoRoot, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", false
	}
	sha = strings.TrimSpace(string(out))
	statusOut, err := exec.CommandContext(ctx, "git", "-C", repoRoot, "status", "--porcelain").Output()
	if err != nil {
		return sha, true
	}
	return sha, strings.TrimSpace(string(statusOut)) != ""
}
