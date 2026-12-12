package policy

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
	"time"
)

type replayRecord struct {
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	At      string `json:"at"`
}

type replayChange struct {
	At      string `json:"at"`
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	Before  Level  `json:"before"`
	After   Level  `json:"after"`
	Message string `json:"message"`
}

func TestGuardReplay(t *testing.T) {
	corpus, root := os.Getenv("SUBSTRATE_GUARD_REPLAY"), os.Getenv("SUBSTRATE_GUARD_REPLAY_ROOT")
	if corpus == "" || root == "" {
		t.Skip("set SUBSTRATE_GUARD_REPLAY to a JSONL file of {command, cwd} records and SUBSTRATE_GUARD_REPLAY_ROOT to the governed repository")
	}
	in, err := os.Open(corpus)
	if err != nil {
		t.Fatalf("open corpus: %v", err)
	}
	defer func() { _ = in.Close() }()
	cfg, present, corrupt := loadCfgForTest(t, root)

	var changes []replayChange
	counts := map[[2]Level]int{}
	total, unparsed := 0, 0
	var slowest time.Duration
	slowestCommand := ""
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<26)
	for scanner.Scan() {
		var rec replayRecord
		if json.Unmarshal(scanner.Bytes(), &rec) != nil || rec.Command == "" {
			continue
		}
		total++
		if _, ok := parseShell(rec.Command); !ok {
			unparsed++
		}
		input := Input{Command: rec.Command, RepoRoot: root, Cwd: EffectiveCwd(root, rec.Cwd), HookEvent: "PreToolUse"}
		before := protectCommandAt(0, input, cfg, present, corrupt, nil)
		started := time.Now()
		after := protectCommandAt(1, input, cfg, present, corrupt, nil)
		if took := time.Since(started); took > slowest {
			slowest, slowestCommand = took, rec.Command
		}
		counts[[2]Level{before.Level, after.Level}]++
		if before.Level != after.Level {
			changes = append(changes, replayChange{At: rec.At, Command: rec.Command, Cwd: rec.Cwd, Before: before.Level, After: after.Level, Message: after.Message})
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	t.Logf("replayed %d commands, %d verdicts changed, %d not parsed", total, len(changes), unparsed)
	t.Logf("slowest whole-command verdict: %s for %.200q", slowest, slowestCommand)
	for pair, n := range counts {
		t.Logf("level %d -> %d: %d", pair[0], pair[1], n)
	}
	if out := os.Getenv("SUBSTRATE_GUARD_REPLAY_OUT"); out != "" {
		data, err := json.MarshalIndent(changes, "", "  ")
		if err != nil {
			t.Fatalf("encode changes: %v", err)
		}
		if err := os.WriteFile(out, append(data, '\n'), 0o600); err != nil {
			t.Fatalf("write changes: %v", err)
		}
	}
}
