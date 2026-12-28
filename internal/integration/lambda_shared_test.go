// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
)

func sharedLambdaFixture() string {
	// The runner parses zone-less incident times in the blueprint timezone.
	// Match the UTC clock used by lambdaCausalCaptures and the RunOnce timestamp.
	return strings.NewReplacer(
		"environments:", "timezone: UTC\nenvironments:",
		"      lambda:", "      lambda:\n        reserved_concurrency: 7",
		"          - name: legacy-fn", `          - {name: neighbour, resource: neighbour}
          - {name: dedicated, resource: dedicated}
          - name: legacy-fn`,
		"    resources:", `    resources:
      - name: neighbour
        kind: concurrency
        size: 10
        hold_ms: 500
        demand: {peak_rps: 2, load: constant}
        shared_concurrency: {group: regional, limit: 11}
      - name: dedicated
        kind: concurrency
        size: 3
        hold_ms: 1000
        demand: {peak_rps: 2, load: constant}`,
		"        size: 20", `        size: 20
        shared_concurrency: {group: regional, limit: 11}
        failed_hold_ms: 300`,
	).Replace(lambdaCausalYAML)
}

func TestSharedLambdaConcurrency(t *testing.T) {
	text := sharedLambdaFixture()
	if _, err := blueprint.Load([]byte(text), runner.Catalog()); err != nil {
		t.Fatalf("shared concurrency blueprint refused: %v", err)
	}
	caps := lambdaCausalCaptures(t, text)
	for _, minute := range []int{5, 15, 27, 37, 43} {
		mc := caps[minute]
		a, b := lambdaFamilies(mc, "enrich-fn"), lambdaFamilies(mc, "neighbour")
		if g := lambdaFamilies(mc, "legacy-fn"); g != (lambdaMinute{invocations: 120, concurrent: 1, duration: 50}) {
			t.Fatalf("legacy changed: %+v", g)
		}
		if g := lambdaFamilies(mc, "dedicated"); g != (lambdaMinute{invocations: 120, concurrent: 2, duration: 1000}) {
			t.Fatalf("dedicated changed: %+v", g)
		}
		active := 13.0
		switch minute {
		case 15: // Local cap of six, no pressure on the neighbour.
			active = 10
			if a.throttles == 0 {
				t.Fatal("member lost its own limit")
			}
		case 27: // Half the invocations occupy 300 + 12 ms, the others 900 ms.
			active = 11
			if math.Abs(a.duration-606) > 1 || math.Abs(a.errors-300) > 1 {
				t.Fatalf("failed occupancy %+v", a)
			}
		case 37: // Only the first member slows. Both receive 11 / (12.6 + 1).
			active = 14
			for _, p := range []struct {
				got lambdaMinute
				n   float64
			}{{a, 600}, {b, 120}} {
				if math.Abs(p.got.invocations-p.n*11/13.6) > 1 || math.Abs(p.got.throttles-p.n*2.6/13.6) > 1 {
					t.Fatalf("unequal admission %+v", p)
				}
			}
		default:
			if a.throttles != 0 || a.invocations != 600 {
				t.Fatalf("under limit %+v", a)
			}
		}
		if minute != 37 && (b.throttles != 0 || b.invocations != 120) {
			t.Fatalf("idle capacity unavailable %+v", b)
		}
		for name, want := range map[string]float64{"aws_lambda_unreserved_concurrent_executions_maximum": active, "aws_lambda_claimed_account_concurrency_maximum": active + 7} {
			count := 0
			for _, s := range mc.All() {
				if s.Name == name {
					count++
					if s.Value != want {
						t.Fatalf("minute %d: %s %v want %v", minute, name, s.Value, want)
					}
				}
			}
			if count != 1 {
				t.Fatalf("%s: %d snapshots", name, count)
			}
		}
	}
	for _, bad := range []string{
		strings.Replace(text, "limit: 11", "limit: 12", 1),
		strings.ReplaceAll(text, "limit: 11", "limit: 0"),
		strings.ReplaceAll(text, "group: regional", "group: 'bad group'"),
		strings.Replace(text, "kind: dependency", "kind: dependency, shared_concurrency: {group: regional, limit: 11}", 1),
		strings.Replace(text, "resource: neighbour", "resource: enrich-fn-concurrency", 1),
	} {
		if _, err := blueprint.Load([]byte(bad), runner.Catalog()); err == nil {
			t.Fatal("accepted invalid shared_concurrency binding")
		}
	}
}

func TestSharedLambdaResends(t *testing.T) {
	data, err := os.ReadFile(causalStoriesPath)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.NewReplacer(
		"            resource: enrich-fn-concurrency", `            resource: enrich-fn-concurrency
            logs: {memory_size_mb: 256, max_memory_used_mb: 87}
          - {name: peer, resource: peer}`,
		"      - name: enrich-fn-concurrency", `      - name: peer
        kind: concurrency
        size: 80
        hold_ms: 1000
        demand: {peak_rps: 40, load: constant}
        shared_concurrency: {group: regional, limit: 70}
      - name: enrich-fn-concurrency
        failed_hold_ms: 500
        shared_concurrency: {group: regional, limit: 70}`,
	).Replace(string(data))
	reg := runner.Catalog()
	res, err := blueprint.Load([]byte(text), reg)
	if err != nil {
		t.Fatal(err)
	}
	mc, lc, tc := &coretest.MetricCapture{}, &coretest.LogCapture{}, &coretest.TraceCapture{}
	r := runner.New(runner.Sinks{Metrics: mc, Logs: lc, Traces: tc}, reg, runner.Options{})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	end := storyAt("08:30")
	for i := 11; i > 0; i-- {
		if err := r.MasterTick(context.Background(), end.Add(-time.Duration(i)*5*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.RunOnce(context.Background(), end); err != nil {
		t.Fatal(err)
	}
	var admitted, throttled, resent, reports float64
	for _, rs := range tc.Resources {
		if rs.Attrs["service.name"] != "intake-api" {
			continue
		}
		for _, s := range rs.Spans {
			if s.Name != "call enrich-fn" {
				continue
			}
			if _, ok := attrStr(span{Span: s}, "http.request.resend_count"); ok {
				resent++
			}
			if code, _ := attrStr(span{Span: s}, "http.response.status_code"); code == "429" {
				throttled++
			} else {
				admitted++
			}
		}
	}
	for _, stream := range lc.Streams {
		if stream.Labels["__aws_cloudwatch_log_group"] == "/aws/lambda/enrich-fn" {
			for _, line := range stream.Lines {
				if strings.HasPrefix(line.Body, "REPORT ") {
					reports++
				}
			}
		}
	}
	g := lambdaFamilies(mc, "enrich-fn")
	if reports != g.invocations || resent == 0 || lambdaFamilies(mc, "peer").throttles == 0 {
		t.Fatalf("reports %v resends %v function %+v", reports, resent, g)
	}
	sameCount(t, "shared admitted", admitted, g.invocations)
	sameCount(t, "shared throttles", throttled, g.throttles)
}

func TestSharedLambdaRegionalIsolation(t *testing.T) {
	const other = `  - name: dev
    cloud:
      provider: aws
      account_id: "444455556666"
      region: eu-west-1
      vpc_id: vpc-dev
      cloudwatch: {albs: 0, s3_buckets: 0, nlb: false, ebs: false, nat_gateway: false, eks: false, firehose: false, private_link: false}
      lambda:
        functions:
          - {name: neighbour, resource: isolated}
    resources:
      - name: isolated
        kind: concurrency
        size: 30
        hold_ms: 1000
        shared_concurrency: {group: regional, limit: 25}
        demand: {peak_rps: 20, load: constant}
`
	for _, env := range []string{other, strings.NewReplacer("444455556666", "111122223333", "eu-west-1", "us-east-2").Replace(other)} {
		text := strings.Replace(sharedLambdaFixture(), "scenarios:", env+"scenarios:", 1)
		reg, res, err := loadLambdaCausal(t, text)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := blueprint.Load([]byte(strings.Replace(text, "resource: isolated", "resource: neighbour", 1)), reg); err == nil {
			t.Fatal("cross-environment binding accepted")
		}
		mc := &coretest.MetricCapture{}
		r := runner.New(runner.Sinks{Metrics: mc, Logs: &coretest.LogCapture{}, Traces: &coretest.TraceCapture{}}, reg, runner.Options{})
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
		if err := r.RunOnce(context.Background(), time.Date(2026, 10, 24, 9, 37, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, s := range mc.All() {
			if s.Name != "aws_lambda_unreserved_concurrent_executions_maximum" {
				continue
			}
			want := 20.0
			if s.Labels["account_id"] == "111122223333" && s.Labels["region"] == "eu-west-1" {
				want = 14
			}
			if s.Value != want {
				t.Fatalf("wrong account usage %+v want %v", s, want)
			}
			seen++
		}
		if seen != 2 {
			t.Fatalf("got %d regional snapshots", seen)
		}
	}
}
