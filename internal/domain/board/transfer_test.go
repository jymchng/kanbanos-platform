package board

import (
	"strings"
	"testing"
)

func versionDocument(format string, version int) TransferDocument {
	return TransferDocument{Format: format, FormatVersion: version}
}

func TestCheckTransferVersion(t *testing.T) {
	cases := []struct {
		name       string
		document   TransferDocument
		status     string
		version    int
		compatible bool
		upgraded   bool
		warning    string
	}{
		{
			name: "legacy export without a numeric version", document: versionDocument(LegacyTransferFormat, 0),
			status: TransferVersionOlder, version: 1, compatible: true, upgraded: true, warning: "no format_version",
		},
		{
			name: "explicit older version", document: versionDocument(TransferFormat, 1),
			status: TransferVersionOlder, version: 1, compatible: true, upgraded: true, warning: "older than",
		},
		{
			name: "current version", document: versionDocument(TransferFormat, CurrentTransferVersion),
			status: TransferVersionCurrent, version: CurrentTransferVersion, compatible: true,
		},
		{
			name: "newer version", document: versionDocument(TransferFormat, CurrentTransferVersion+1),
			status: TransferVersionNewer, version: CurrentTransferVersion + 1, compatible: false, warning: "newer than",
		},
		{
			name: "unsupported old version", document: versionDocument(TransferFormat, 0),
			// 0 means "missing", which is the legacy v1 path, not an invalid version.
			status: TransferVersionOlder, version: 1, compatible: true, upgraded: true, warning: "no format_version",
		},
		{
			name: "negative version", document: versionDocument(TransferFormat, -1),
			status: TransferVersionIncompatible, version: -1, compatible: false, warning: "not supported",
		},
		{
			name: "unknown format", document: versionDocument("other.board/v1", 2),
			status: TransferVersionIncompatible, version: 2, compatible: false, warning: "unsupported board document format",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := CheckTransferVersion(tc.document)
			if info.Status != tc.status || info.Version != tc.version || info.Compatible != tc.compatible || info.Upgraded != tc.upgraded {
				t.Fatalf("info = %+v, want status=%s version=%d compatible=%v upgraded=%v",
					info, tc.status, tc.version, tc.compatible, tc.upgraded)
			}
			if tc.warning != "" && !strings.Contains(strings.Join(info.Warnings, " "), tc.warning) {
				t.Fatalf("warnings = %v, want %q", info.Warnings, tc.warning)
			}
		})
	}
}

func TestUpgradeTransferDocument(t *testing.T) {
	upgraded := UpgradeTransferDocument(versionDocument(LegacyTransferFormat, 0))
	if upgraded.Format != TransferFormat || upgraded.FormatVersion != CurrentTransferVersion {
		t.Fatalf("upgraded = %+v", upgraded)
	}
}
