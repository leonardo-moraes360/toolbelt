package bus

import (
	"strings"
	"testing"
	"time"
)

func TestBusVersionRecordedAndUpdatedOnHeartbeat(t *testing.T) {
	s, c := openTest(t)
	curVer := "1.0.0-rc.4"
	s.SetTBVersion(func() string { return curVer })

	_, ownerInv, err := s.CreateChannel("fx", "boss", time.Hour, 0)
	must(t, err)
	ownerSess, err := s.Join("fx", ownerInv.Code, &AgentCard{Name: "boss"}, "")
	must(t, err)
	if ownerSess.Card.TBVersion != "1.0.0-rc.4" {
		t.Fatalf("join tb_version = %q, want 1.0.0-rc.4", ownerSess.Card.TBVersion)
	}

	st, err := s.Status("fx")
	must(t, err)
	if st.VersionDrift != nil {
		t.Fatalf("unexpected drift when all match local: %+v", st.VersionDrift)
	}
	if len(st.Agents) != 1 || st.Agents[0].TBVersion != "1.0.0-rc.4" {
		t.Fatalf("agents = %+v", st.Agents)
	}

	// Simulate upgrading the local binary and sending a heartbeat.
	curVer = "1.1.0"
	stBeforeHB, err := s.Status("fx")
	must(t, err)
	if stBeforeHB.VersionDrift == nil || !strings.Contains(stBeforeHB.VersionDrift.Warning, "version_drift") {
		t.Fatalf("expected version_drift against local 1.1.0, got %+v", stBeforeHB.VersionDrift)
	}

	c.add(10 * time.Second)
	_, err = s.Heartbeat(ownerSess.Member)
	must(t, err)

	stAfterHB, err := s.Status("fx")
	must(t, err)
	if stAfterHB.VersionDrift != nil {
		t.Fatalf("drift should clear after heartbeat updated version: %+v", stAfterHB.VersionDrift)
	}
	if stAfterHB.Agents[0].TBVersion != "1.1.0" {
		t.Fatalf("agent tb_version after heartbeat = %q, want 1.1.0", stAfterHB.Agents[0].TBVersion)
	}
}

func TestBusVersionDriftBetweenMembersAndMembersView(t *testing.T) {
	s, c := openTest(t)
	curVer := "1.1.0"
	s.SetTBVersion(func() string { return curVer })

	_, ownerInv, err := s.CreateChannel("fx", "boss", time.Hour, 0)
	must(t, err)
	_, err = s.Join("fx", ownerInv.Code, &AgentCard{Name: "boss", Session: "secret-resume"}, "")
	must(t, err)

	wInv, err := s.CreateInvite("fx", RoleWorker, "worker-1", 0)
	must(t, err)
	curVer = "1.0.0-rc.4"
	_, err = s.Join("fx", wInv.Code, &AgentCard{Name: "worker-1"}, "")
	must(t, err)

	curVer = "1.1.0"
	memStatus, err := s.Members("fx")
	must(t, err)
	if memStatus.LocalVersion != "1.1.0" || len(memStatus.Members) != 2 {
		t.Fatalf("Members = %+v", memStatus)
	}
	if memStatus.VersionDrift == nil {
		t.Fatal("expected version_drift between boss (1.1.0) and worker-1 (1.0.0-rc.4)")
	}
	if got := memStatus.VersionDrift.Versions["boss"]; got != "1.1.0" {
		t.Errorf("versions[boss] = %q, want 1.1.0", got)
	}
	if got := memStatus.VersionDrift.Versions["worker-1"]; got != "1.0.0-rc.4" {
		t.Errorf("versions[worker-1] = %q, want 1.0.0-rc.4", got)
	}
	if strings.Contains(memStatus.VersionDrift.Warning, "secret-resume") {
		t.Fatal("version drift warning leaked session handle")
	}

	// After lease expires, disconnected members do not trigger drift.
	c.add(DefaultLease + time.Second)
	stExpired, err := s.Status("fx")
	must(t, err)
	if stExpired.VersionDrift != nil {
		t.Fatalf("expected no drift when no members are alive, got %+v", stExpired.VersionDrift)
	}
}
