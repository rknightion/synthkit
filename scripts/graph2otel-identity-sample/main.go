// SPDX-License-Identifier: AGPL-3.0-only

// Command graph2otel-identity-sample writes an offline corpus for the privacy guards.
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

func main() {
	if err := writeSample(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "could not write identity sample")
		os.Exit(1)
	}
}

func writeSample(w io.Writer) error {
	out := bufio.NewWriter(w)
	for _, seed := range [...]uint64{42, ^uint64(0)} {
		g := identity.New(seed)
		for i := range uint64(22_000) {
			p := g.Person(i)
			if _, err := fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s %s %s\n",
				p.DisplayName, p.UPN, g.DeviceName(i), g.RoomName(i), g.SiteName(i), g.PhoneNumber(i),
				g.PrivateIPv4(i), g.DocumentationIPv4(i), g.Domain(), g.SiteSubnet(i)); err != nil {
				return err
			}
		}
	}
	return out.Flush()
}
