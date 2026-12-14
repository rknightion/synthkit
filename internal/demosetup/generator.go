// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// GeneratorStatus is the processor diff for the existing global Tempo resource.
// Processor configuration alone does not prove that generated series are present.
type GeneratorStatus struct {
	State            string   `json:"state"`
	Current          []string `json:"current"`
	Add              []string `json:"add"`
	EnableCollection bool     `json:"enable_collection"`
	Revision         string   `json:"revision,omitempty"`
}

const generatorAPI = "metricsgenerator.ext.grafana.com/v1"

var generatorNamespace = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type generatorResource struct {
	APIVersion string                     `json:"apiVersion"`
	Kind       string                     `json:"kind"`
	Metadata   json.RawMessage            `json:"metadata"`
	Spec       map[string]json.RawMessage `json:"spec"`
	Status     json.RawMessage            `json:"status,omitempty"`
}

type generatorPlan struct {
	status                        GeneratorStatus
	object                        generatorResource
	path, namespace, version, uid string
	singleWriteCandidate          bool
}

func (a *adminClient) CheckGenerator(ctx context.Context) (GeneratorStatus, error) {
	p, err := a.generatorPreview(ctx)
	if err != nil {
		return GeneratorStatus{State: "unavailable"}, err
	}
	return p.status, nil
}

func (a *adminClient) generatorPreview(ctx context.Context) (generatorPlan, error) {
	var settings struct {
		Namespace string                     `json:"namespace"`
		Toggles   map[string]json.RawMessage `json:"featureToggles"`
	}
	if _, err := a.do(ctx, http.MethodGet, "/api/frontend/settings", nil, &settings); err != nil {
		return generatorPlan{}, err
	}
	if !generatorNamespace.MatchString(settings.Namespace) {
		return generatorPlan{}, errors.New("invalid Grafana namespace")
	}
	p := generatorPlan{
		namespace: settings.Namespace,
		path:      "/apis/" + generatorAPI + "/namespaces/" + settings.Namespace + "/tempometricsgeneratorconfigs/global",
	}
	if _, err := a.do(ctx, http.MethodGet, p.path, nil, &p.object); err != nil {
		return generatorPlan{}, err
	}
	var meta struct {
		Namespace       string  `json:"namespace"`
		Name            string  `json:"name"`
		UID             string  `json:"uid"`
		ResourceVersion string  `json:"resourceVersion"`
		DeletionTime    *string `json:"deletionTimestamp"`
	}
	obj := p.object
	if obj.APIVersion != generatorAPI || obj.Kind != "TempoMetricsGeneratorConfig" || obj.Spec == nil ||
		json.Unmarshal(obj.Metadata, &meta) != nil || meta.Name != "global" || meta.Namespace != settings.Namespace ||
		strings.TrimSpace(meta.ResourceVersion) == "" || meta.ResourceVersion == "0" || meta.DeletionTime != nil {
		return generatorPlan{}, errors.New("invalid Tempo metrics generator identity")
	}
	p.version, p.uid = meta.ResourceVersion, meta.UID
	var err error
	p.status, err = generatorDiff(obj)
	if err != nil {
		return generatorPlan{}, err
	}
	// Legacy stack overrides come from frontend settings in Knowledge Graph.
	// OpenFeature rollout flags can only be evaluated after confirmation.
	legacy, exists := settings.Toggles["tempoCRDDoubleWrite"]
	p.singleWriteCandidate = settings.Toggles != nil && (!exists || string(legacy) == "false")
	if p.status.State == "missing" && p.singleWriteCandidate {
		// Bind confirmation to the origin, namespace, exact object and proposed diff.
		encoded, err := json.Marshal([]any{a.origin, p.path, p.uid, p.version, obj.Spec, p.status})
		if err != nil {
			return generatorPlan{}, errors.New("invalid Tempo processor preview")
		}
		p.status.Revision = fmt.Sprintf("%x", sha256.Sum256(encoded))
	}
	return p, nil
}

func generatorDiff(obj generatorResource) (GeneratorStatus, error) {
	unavailable := GeneratorStatus{State: "unavailable"}
	diff := GeneratorStatus{State: "ready", Current: []string{}, Add: []string{}}
	if raw, ok := obj.Spec["processors"]; ok {
		if json.Unmarshal(raw, &diff.Current) != nil || diff.Current == nil {
			return unavailable, errors.New("invalid Tempo processors")
		}
	}
	if raw, ok := obj.Spec["disable_collection"]; ok {
		if string(raw) != "true" && string(raw) != "false" {
			return unavailable, errors.New("invalid Tempo collection setting")
		}
		diff.EnableCollection = string(raw) == "true"
	}
	for i, name := range diff.Current {
		switch name {
		case "span-metrics", "span-metrics-count", "span-metrics-latency", "span-metrics-size",
			"service-graphs", "service-graphs-request", "service-graphs-latency", "service-graphs-connection-info", "host-info":
		default:
			return unavailable, errors.New("unrecognised Tempo processor")
		}
		if slices.Contains(diff.Current[:i], name) {
			return unavailable, errors.New("duplicate Tempo processor")
		}
	}

	// Keep custom sub-processors. Only request the missing count or latency
	// component where a stack already selects individual span metrics.
	has := func(name string) bool { return slices.Contains(diff.Current, name) }
	if !has("span-metrics") {
		if has("span-metrics-count") || has("span-metrics-latency") || has("span-metrics-size") {
			for _, name := range []string{"span-metrics-count", "span-metrics-latency"} {
				if !has(name) {
					diff.Add = append(diff.Add, name)
				}
			}
		} else {
			diff.Add = append(diff.Add, "span-metrics")
		}
	}
	// The parent processor already includes requests and errors.
	if !has("service-graphs") && !has("service-graphs-request") {
		diff.Add = append(diff.Add, "service-graphs-request")
	}
	if len(diff.Add) > 0 || diff.EnableCollection {
		diff.State = "missing"
	}
	return diff, nil
}

// An explicit operator confirmation permits one read-only bulk evaluation.
// Require both rollout flags and refuse every mixed or unknown write mode.
func (a *adminClient) checkGeneratorWriter(ctx context.Context, namespace string) error {
	var permissions map[string][]string
	if _, err := a.do(ctx, http.MethodGet, "/api/access-control/user/permissions?reloadcache=true", nil, &permissions); err != nil {
		return err
	}
	if scopes, ok := permissions["grafana-asserts-app.activation:write"]; !ok || scopes == nil {
		return errors.New("missing Knowledge Graph activation permission")
	}
	var response struct {
		Flags []struct {
			Key       string          `json:"key"`
			Value     json.RawMessage `json:"value"`
			ErrorCode string          `json:"errorCode"`
			Reason    string          `json:"reason"`
		} `json:"flags"`
	}
	payload := map[string]any{"context": map[string]string{"namespace": namespace}}
	if _, err := a.do(ctx, http.MethodPost, "/ofrep/v1/evaluate/flags", payload, &response); err != nil {
		return err
	}
	flags := map[string]string{}
	for _, flag := range response.Flags {
		switch flag.Key {
		case "tempo.crd.primary", "tempo.crd.doubleWrite", "tempoCRDDoubleWrite":
			_, duplicate := flags[flag.Key]
			if duplicate || flag.ErrorCode != "" || flag.Reason == "ERROR" {
				return errors.New("invalid Tempo rollout flags")
			}
			flags[flag.Key] = string(flag.Value)
		}
	}
	legacy, exists := flags["tempoCRDDoubleWrite"]
	if flags["tempo.crd.primary"] != "true" || flags["tempo.crd.doubleWrite"] != "false" || (exists && legacy != "false") {
		return errors.New("cannot confirm a single versioned Tempo writer")
	}
	return nil
}

// ApplyGenerator changes only the two previewed fields of an existing global
// resource. Its resourceVersion guards the PUT. Never create, fall back or retry.
func (a *adminClient) ApplyGenerator(ctx context.Context, revision string) (GeneratorStatus, error) {
	unavailable := GeneratorStatus{State: "unavailable"}
	if revision == "" {
		return unavailable, errors.New("preview Tempo changes before confirming")
	}
	p, err := a.generatorPreview(ctx)
	if err != nil {
		return unavailable, err
	}
	if p.status.State != "missing" || p.status.Revision != revision {
		return unavailable, errors.New("the Tempo preview has changed")
	}
	if err := a.checkGeneratorWriter(ctx, p.namespace); err != nil {
		return unavailable, err
	}
	if len(p.status.Add) > 0 {
		processors, err := json.Marshal(slices.Concat(p.status.Current, p.status.Add))
		if err != nil {
			return unavailable, err
		}
		p.object.Spec["processors"] = processors
	}
	if p.status.EnableCollection {
		p.object.Spec["disable_collection"] = json.RawMessage("false")
	}
	if _, err := a.do(ctx, http.MethodPut, p.path, p.object, nil); err != nil {
		return unavailable, err
	}
	got, err := a.generatorPreview(ctx)
	if err != nil {
		return unavailable, err
	}
	if got.path != p.path || got.uid != p.uid || got.version == p.version || got.status.State != "ready" || !reflect.DeepEqual(got.object.Spec, p.object.Spec) {
		return unavailable, errors.New("could not verify the Tempo change")
	}
	return got.status, nil
}
