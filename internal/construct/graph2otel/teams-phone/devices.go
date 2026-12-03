// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

type deviceRow struct {
	id, manufacturer, model, modified      string
	health, connection, connectionModified string
	softwareUpdateReported                 bool
}

func projectDevices(rows []deviceRow) []twin {
	logs := make([]twin, 0, len(rows))
	for _, row := range rows {
		attrs := present(map[string]string{
			"device_id": row.id, "manufacturer": row.manufacturer, "model": row.model,
			"last_modified_date_time": row.modified, "health_status": row.health,
			"connection_status": row.connection, "connection_last_modified_date_time": row.connectionModified,
		})
		attrs["device_type"] = "sip"
		readout := "not_reported"
		if row.softwareUpdateReported {
			readout = "reported"
		}
		attrs["software_update_readout"] = readout
		logs = append(logs, twin{"m365.teams.sip_device", "Teams SIP device snapshot", attrs})
	}
	return logs
}
