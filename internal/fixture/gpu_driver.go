// SPDX-License-Identifier: AGPL-3.0-only

package fixture

import "time"

// GPUDriverEvent is one fresh observation on an admitted HGX device. XidCount
// and SwitchExample are independent. A retained metric is never a new event.
type GPUDriverEvent struct {
	At                time.Time
	Node              *GPUNode
	GPU               GPU
	XidCode, XidCount int
	SwitchExample     bool
}
