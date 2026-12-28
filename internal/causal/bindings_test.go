// SPDX-License-Identifier: AGPL-3.0-only

package causal

import "testing"

func TestResolveDatabaseBinding(t *testing.T) {
	s := set(
		Resource{Name: "db", Kind: KindDependency},
		Resource{Name: "db-prod", Kind: KindPool},
		Resource{Name: "fn", Kind: KindConcurrency},
	)
	for env, want := range map[string]string{"PROD": "db-prod", "dev": "db", "": "db"} {
		r, err := s.ResolveDatabaseBinding("rds", "orders", "db", env)
		if err != nil || r.Name != want {
			t.Errorf("environment %q resolved %q, %v, want %q", env, r.Name, err, want)
		}
	}
	for _, tc := range []struct {
		set        Set
		name, want string
	}{
		{Set{}, "db", `rds: database "orders" resource "db": the blueprint declares no environments[].resources`},
		{s, "absent", `rds: database "orders" resource "absent" is not a declared resource`},
		{s, "fn", `rds: database "orders" resource "fn" is a concurrency resource; want kind dependency or pool`},
	} {
		if _, err := tc.set.ResolveDatabaseBinding("rds", "orders", tc.name, "prod"); err == nil || err.Error() != tc.want {
			t.Errorf("resource %q error = %v, want %q", tc.name, err, tc.want)
		}
	}
}
