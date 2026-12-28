package application

import (
	"slices"
	"testing"

	"runfoundry/internal/domain/entity"
)

func TestSupervisionCapabilities(t *testing.T) {
	both := []string{entity.CapabilityAutoFix, entity.CapabilityMetadataFix}
	for _, tc := range []struct {
		name             string
		live, fullAccess bool
		setting          string
		want             []string
	}{
		{"demo default", false, false, "", both},
		{"sandboxed live default", true, false, "", both},
		// Full-access agents run unsandboxed: nothing is granted, whatever the setting.
		{"full access", true, true, "", nil},
		{"full access ignores the setting", true, true, "auto_fix,metadata_fix", nil},
		{"none", false, false, "none", nil},
		{"metadata only", true, false, " metadata_fix ", []string{entity.CapabilityMetadataFix}},
		// Conflict resolution is never granted.
		{"conflict resolution", false, false, "conflict_resolution,auto_fix,auto_fix", []string{entity.CapabilityAutoFix}},
	} {
		if got := supervisionCapabilities(tc.live, tc.fullAccess, tc.setting); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}
