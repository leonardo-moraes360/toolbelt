package contract

import (
	"os"
	"strings"
	"testing"
)

func TestAPIVersionMatchesLockedContractAndV2(t *testing.T) {
	raw, err := os.ReadFile("contracts/api_version.txt")
	if err != nil {
		t.Fatalf("reading locked contract: %v", err)
	}
	locked := strings.TrimSpace(string(raw))
	got := APIVersion()
	if got != locked {
		t.Errorf("APIVersion() = %q, must match locked contract %q", got, locked)
	}
	if got != "v2" {
		t.Errorf("APIVersion() = %q, spec requires %q", got, "v2")
	}
}
