// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	vendor     = "Fictional Workshop"
	eosVersion = "EOS Version"
)

type product struct{ name, code string }

var products = [...]product{
	{"Fictional Document Viewer", "document_viewer"}, {"Fictional Workbench", "workbench"},
	{"Fictional Calendar", "calendar"}, {"Fictional Archive", "archive"},
	{"Fictional Notes", "notes"}, {"Fictional Inventory", "inventory"},
}

type install struct {
	device          device
	product         product
	version, status string
}

func (in install) attributes() attrs {
	a := in.device.attributes()
	a["software_vendor"], a["software_name"], a["software_version"] = vendor, in.product.name, in.version
	return a
}

func (e *estate) installs(yield func(install)) {
	// A small common app image, with an older document viewer left on a
	// minority of endpoints after a rollout. Most installations are current.
	for _, d := range e.devices {
		for j, p := range products {
			in := install{device: d, product: p, version: "3.2.0"}
			if j == 0 && d.slot%7 == 0 {
				in.version, in.status = "2.4.0", eosVersion
			}
			yield(in)
		}
	}
}

type inventoryCount struct {
	rows              int
	devices, entities map[string]bool
}

func (c *inventoryCount) add(device, entity string) {
	if c.rows == 0 {
		c.devices, c.entities = map[string]bool{}, map[string]bool{}
	}
	c.rows++
	c.devices[device], c.entities[entity] = true, true
}

func (e *estate) software(t *common.Tick) {
	groups := map[string]*inventoryCount{}
	e.installs(func(in install) {
		g := groups[in.status]
		if g == nil {
			g = &inventoryCount{}
			groups[in.status] = g
		}
		g.add(in.device.id, in.product.name)
		a := in.attributes()
		a["product_code_cpe"] = "fictional_workshop:" + in.product.code + ":" + in.version
		severity := otlp.SeverityInfo
		if in.status != "" {
			a["end_of_support_status"] = in.status
			a["end_of_support_date"] = e.daysAgo(45)
			severity = otlp.SeverityWarn
		}
		logTwin(t, "defender.software", fmt.Sprintf("%s %s %s on %s (eos=%q)", vendor, in.product.name, in.version, in.device.name, in.status), a, severity)
	})
	var installs, devices, products []otlp.NumberPoint
	t.Rows(len(groups))
	for _, status := range []string{"", eosVersion} {
		if g := groups[status]; g != nil {
			t.HuntQuery("software_twin")
			// Unlike the twin, the gauge has a meaningful empty (supported) bucket.
			a := attrs{"end_of_support_status": status}
			installs = append(installs, point(a, float64(g.rows)))
			devices = append(devices, point(a, float64(len(g.devices))))
			products = append(products, point(a, float64(len(g.entities))))
		}
	}
	gauge(t, "defender.software.installs", "{install}", "Installed-software instances (device x product x version), by end-of-support status.", installs)
	gauge(t, "defender.software.eos_devices", "{device}", "Devices carrying software in a given end-of-support status.", devices)
	gauge(t, "defender.software.products", "{product}", "Distinct products (vendor x name), by end-of-support status.", products)
}
