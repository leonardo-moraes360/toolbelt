package bus

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// VersionDrift reports a tb binary version mismatch among connected (alive)
// bus members or between connected members and the local tb binary.
type VersionDrift struct {
	LocalVersion string            `json:"local_version"`
	Versions     map[string]string `json:"versions"`
	Warning      string            `json:"warning"`
}

// MembersStatus is the structured output for `tb bus members <channel>`.
type MembersStatus struct {
	Channel      string        `json:"channel"`
	LocalVersion string        `json:"local_version"`
	Members      []AgentLease  `json:"members"`
	VersionDrift *VersionDrift `json:"version_drift,omitempty"`
}

func (s *Store) stampJoinVersion(card *AgentCard) {
	if strings.TrimSpace(card.TBVersion) == "" {
		card.TBVersion = s.currentTBVersion()
		return
	}
	card.TBVersion = normalizeTBVersion(card.TBVersion)
}

func normalizeTBVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

func extractCardTBVersion(cardJSON string) string {
	var parsed struct {
		TBVersion string `json:"tb_version"`
	}
	if json.Unmarshal([]byte(cardJSON), &parsed) != nil {
		return ""
	}
	return normalizeTBVersion(parsed.TBVersion)
}

func setCardTBVersion(cardJSON, tbVer string) (string, bool) {
	norm := normalizeTBVersion(tbVer)
	if norm == "" {
		return cardJSON, false
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(cardJSON), &obj); err != nil || obj == nil {
		return cardJSON, false
	}
	if existing, ok := obj["tb_version"].(string); ok && normalizeTBVersion(existing) == norm {
		return cardJSON, false
	}
	obj["tb_version"] = norm
	b, err := json.Marshal(obj)
	if err != nil {
		return cardJSON, false
	}
	return string(b), true
}

func stampCardTBVersion(tx *sql.Tx, channel, name, tbVer string) error {
	if normalizeTBVersion(tbVer) == "" {
		return nil
	}
	var raw string
	if err := tx.QueryRow(`SELECT card FROM agents WHERE channel = ? AND name = ?`, channel, name).Scan(&raw); err != nil {
		return err
	}
	updated, changed := setCardTBVersion(raw, tbVer)
	if !changed {
		return nil
	}
	_, err := tx.Exec(`UPDATE agents SET card = ? WHERE channel = ? AND name = ?`, updated, channel, name)
	return err
}

// detectVersionDrift checks connected (alive) agents for binary version drift
// against each other or against localVersion. Returns nil when all connected
// members agree with each other and with localVersion (or when none are alive).
func detectVersionDrift(agents []AgentLease, localVersion string) *VersionDrift {
	localNorm := normalizeTBVersion(localVersion)
	if localNorm == "" {
		localNorm = "unknown"
	}

	versions := map[string]string{}
	distinct := map[string]bool{}
	differsFromLocal := false
	for i := range agents {
		a := &agents[i]
		if !a.Alive {
			continue
		}
		v := normalizeTBVersion(a.TBVersion)
		if v == "" {
			v = "unknown"
		}
		versions[a.Name] = v
		distinct[v] = true
		if v != localNorm {
			differsFromLocal = true
		}
	}
	if len(versions) == 0 || (len(distinct) <= 1 && !differsFromLocal) {
		return nil
	}

	return &VersionDrift{
		LocalVersion: localNorm,
		Versions:     versions,
		Warning:      formatVersionDriftWarning(localNorm, versions),
	}
}

func formatVersionDriftWarning(localNorm string, versions map[string]string) string {
	names := make([]string, 0, len(versions))
	for name := range versions {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+"="+versions[name])
	}
	return fmt.Sprintf("version_drift: connected bus members have mismatched tb versions (local=%s; %s); align all participants to the same tb version",
		localNorm, strings.Join(pairs, ", "))
}

// Members returns channel member leases and version drift information.
func (s *Store) Members(channel string) (MembersStatus, error) {
	st, err := s.Status(channel)
	if err != nil {
		return MembersStatus{}, err
	}
	return MembersStatus{
		Channel:      st.Channel,
		LocalVersion: s.currentTBVersion(),
		Members:      st.Agents,
		VersionDrift: st.VersionDrift,
	}, nil
}
