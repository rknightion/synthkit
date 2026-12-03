// SPDX-License-Identifier: AGPL-3.0-only

package intuneconfig

import (
	"crypto/sha256"
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type device struct {
	user                  common.User
	id, name, os, version string
	index, cohort         int
}

type estate struct {
	tenant        string
	windows, macs []device
	users         []common.User
	apps          []app
}

func newEstate(w *common.World, roster []devicefacts.Device) *estate {
	e := &estate{tenant: w.TenantID, users: w.Users}
	names := identity.New(w.Seed)
	// Match the managed-device lane: one enrolled work computer per user,
	// mostly Windows with a macOS minority. BYOD app registrations are separate.
	for i, user := range w.Users {
		cohort := devicefacts.CohortAt(w.Seed, i)
		d := device{user: user, name: names.DeviceName(uint64(i)), index: i,
			cohort: int(cohort), os: "Windows", version: "10.0.26100.3000"}
		if i < len(roster) {
			d.id = string(roster[i].IntuneID)
		}
		if !cohort.IsWindows() {
			d.os, d.version = "macOS", "15.6.1"
			e.macs = append(e.macs, d)
		} else {
			e.windows = append(e.windows, d)
		}
	}
	e.apps = appCatalogue(e)
	return e
}

func entityID(namespace, tenant, key string) string {
	b := sha256.Sum256([]byte(namespace + "\x00" + tenant + "\x00" + key))
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// bucketCounts keeps encounter order so identical snapshots have deterministic point order.
type bucketCounts[K comparable] struct {
	counts map[K]int
	keys   []K
}

func (b *bucketCounts[K]) add(key K, n int) {
	if b.counts == nil {
		b.counts = make(map[K]int)
	}
	if _, exists := b.counts[key]; !exists {
		b.keys = append(b.keys, key)
	}
	b.counts[key] += n
}

func (b *bucketCounts[K]) points(attributes func(K) attrs) []otlp.NumberPoint {
	points := make([]otlp.NumberPoint, 0, len(b.keys))
	for _, k := range b.keys {
		points = append(points, point(b.counts[k], attributes(k)))
	}
	return points
}

func statePoints(key string, labels []string, counts []int, dimensions attrs) []otlp.NumberPoint {
	points := make([]otlp.NumberPoint, 0, len(labels))
	for i, label := range labels {
		a := make(attrs, len(dimensions)+1)
		for k, v := range dimensions {
			a[k] = v
		}
		a[key] = label
		points = append(points, point(counts[i], a))
	}
	return points
}
