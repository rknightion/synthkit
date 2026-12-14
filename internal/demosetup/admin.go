// SPDX-License-Identifier: AGPL-3.0-only

// Package demosetup manages explicit, operator-initiated demo setup actions.
package demosetup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type adminClient struct {
	ingestTenant string // Set only for the separate experiment ingest client.
	origin       string
	token        string
	client       *http.Client
}

func httpsOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.ContainsAny(raw, "?#") {
		return "", errors.New("demo setup requires an HTTPS origin")
	}
	return "https://" + u.Host, nil
}

func newAdmin(grafanaURL, grafanaToken string) (*adminClient, error) {
	origin, err := httpsOrigin(grafanaURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(grafanaToken) == "" {
		return nil, errors.New("demo setup requires a Grafana service account token")
	}
	return &adminClient{
		origin: origin,
		token:  grafanaToken,
		client: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// do sends a single request to a server-selected Grafana API path. Both the
// transport error and any response body may contain sensitive data.
func (a *adminClient) do(ctx context.Context, method, path string, payload, result any) (int, error) {
	validPath := strings.HasPrefix(path, "/api/") ||
		strings.HasPrefix(path, "/apis/metricsgenerator.ext.grafana.com/v1/namespaces/") ||
		(path == "/ofrep/v1/evaluate/flags" && method == http.MethodPost)
	validMethod := method == http.MethodGet || method == http.MethodPost || method == http.MethodPut
	if a.ingestTenant != "" {
		validPath = (path == "/api/v1/generations:export" && method == http.MethodPost) ||
			path == "/api/v1/experiment-runs:upsert" || strings.HasPrefix(path, "/api/v1/experiment-runs/")
		validMethod = method == http.MethodGet || method == http.MethodPost || method == http.MethodPatch
	}
	if !validPath || !validMethod {
		return 0, errors.New("invalid Grafana API request")
	}
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, errors.New("invalid Grafana request payload")
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.origin+path, body)
	if err != nil {
		return 0, errors.New("invalid Grafana request")
	}
	if a.ingestTenant != "" {
		req.SetBasicAuth(a.ingestTenant, a.token)
		req.Header.Set("X-Scope-OrgID", a.ingestTenant)
	} else {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return 0, errors.New("request to Grafana failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("received HTTP %d from Grafana", resp.StatusCode)
	}
	if result != nil {
		const maxResponse = 4 << 20
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
		if err != nil || len(data) > maxResponse || json.Unmarshal(data, result) != nil {
			return resp.StatusCode, errors.New("invalid Grafana response")
		}
	}
	return resp.StatusCode, nil
}

const pluginPath = "/api/plugins/grafana-agento11y-app"

type pluginSettings struct {
	Enabled  bool `json:"enabled"`
	JSONData struct {
		TenantID json.RawMessage `json:"tenantId"`
		AgentURL string          `json:"agento11yApiURL"`
		OTLPURL  string          `json:"otlpGatewayUrl"`
	} `json:"jsonData"`
}

func (a *adminClient) pluginSettings(ctx context.Context) (pluginSettings, error) {
	var settings pluginSettings
	_, err := a.do(ctx, http.MethodGet, pluginPath+"/settings", nil, &settings)
	return settings, err
}

// checkBinding compares the plugin's declared tenant and API origin with the
// delivery destination before a write, including on an empty stack.
func (a *adminClient) checkBinding(ctx context.Context, tenantID, sigilEndpoint string) error {
	settings, err := a.pluginSettings(ctx)
	if err != nil {
		return err
	}
	return settings.checkDestination(tenantID, sigilEndpoint)
}

func (settings pluginSettings) checkDestination(tenantID, sigilEndpoint string) error {
	var tenant string
	if json.Unmarshal(settings.JSONData.TenantID, &tenant) != nil {
		// Cloud can provision tenantId as a JSON number.
		var number json.Number
		if json.Unmarshal(settings.JSONData.TenantID, &number) == nil {
			tenant = number.String()
		}
	}
	configured, err := httpsOrigin(sigilEndpoint)
	if err != nil {
		return err
	}
	remote, err := httpsOrigin(settings.JSONData.AgentURL)
	if err != nil || !settings.Enabled || tenant == "" || tenant != tenantID || !strings.EqualFold(configured, remote) {
		return errors.New("the Agent Observability plugin does not match the configured delivery destination")
	}
	return nil
}
