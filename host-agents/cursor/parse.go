package cursor

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/TechX-Corp/xoradlc-plugin/internal/usage"
)

// Host implements usage.Host for Cursor Agent.
type Host struct{}

func (Host) Tool() string { return usage.ToolCursor }

func (Host) AgentEmail() *string { return AgentEmail() }

// ParseNew records one usage turn per successful turn_ended line in the Cursor transcript.
// Model name is taken from hook stdin (HookPayload.model / model_id) in usage.Report, not from JSONL.
func (Host) ParseNew(sessionID, transcriptPath string, subagent bool, afterTurnID string) ([]usage.Record, string, error) {
	if transcriptPath == "" {
		return nil, afterTurnID, nil
	}
	f, err := os.Open(transcriptPath)
	if err != nil {
		return nil, afterTurnID, err
	}
	defer f.Close()

	type endLine struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	seenAfter := afterTurnID == ""
	var recs []usage.Record
	lastID := afterTurnID
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e endLine
		if err := json.Unmarshal(line, &e); err != nil || e.Type != "turn_ended" {
			continue
		}
		if strings.EqualFold(e.Status, "error") {
			continue
		}
		n++
		// The API dedupes on (user, tool, turn_id), not session: the session id keeps turn ids unique.
		turnID := fmt.Sprintf("%s:turn-%d", sessionID, n)
		if !seenAfter {
			if turnID == afterTurnID {
				seenAfter = true
			}
			continue
		}
		recs = append(recs, usage.Record{
			Tool:       usage.ToolCursor,
			SessionID:  sessionID,
			TurnID:     turnID,
			IsSubagent: subagent,
			OccurredAt: time.Now().UTC(),
		})
		lastID = turnID
	}
	return recs, lastID, sc.Err()
}