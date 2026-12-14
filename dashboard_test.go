package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sfathall/aide/agent"
	"github.com/sfathall/aide/config"
	"github.com/sfathall/aide/store"
	"github.com/sfathall/aide/tasks"
)

func TestDashboardData(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tasksPath := filepath.Join(t.TempDir(), "tasks.yaml")
	yaml := `tasks:
  - {id: hello, name: Hello, type: agent, agent_mode: scheduled, enabled: true, schedule: "@hourly", cmd: {name: hello, cmd: "echo SECRETCMD"}}
`
	if err := os.WriteFile(tasksPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	tc, err := tasks.Load(tasksPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sched := newScheduler(ctx, nil, nil, agent.NewHeartbeatTracker())
	sched.onRun = func(r store.TaskRun) {
		if err := db.RecordTaskRun(r); err != nil {
			t.Error(err)
		}
	}
	task := tc.EnabledTasks()[0]
	if err := sched.add(task); err != nil {
		t.Fatal(err)
	}
	sched.start()
	defer sched.stop()
	sched.run(task)

	now := time.Now()
	for i, cost := range []float64{0.25, 1} {
		e := store.UsageEvent{At: now.AddDate(0, 0, -10*i), Source: "agent", Name: "bot", CostUSD: cost, InputTokens: 5}
		if err := db.RecordUsage(e); err != nil {
			t.Fatal(err)
		}
	}
	d := &dashboard{db: db, sched: sched, tasksPath: tasksPath,
		cfg: &config.Config{Agents: []config.Agent{{ID: "bot", Token: "SECRETTOKEN"}}}}
	got, err := d.data(now)
	if err != nil {
		t.Fatal(err)
	}
	data := got.(dashboardData)
	if data.Cost != (spend{Today: 0.25, Week: 0.25, Month: 1.25, All: 1.25}) {
		t.Errorf("cost = %+v", data.Cost)
	}
	if len(data.Consumers) != 1 || data.Consumers[0].Calls != 2 || !data.Consumers[0].Registered {
		t.Errorf("consumers = %+v", data.Consumers)
	}
	v := data.Tasks[0]
	if v.LastRun == nil || v.LastRun.Status != "ok" || v.Runs7d != 1 || v.NextRun == nil {
		t.Errorf("task = %+v", v)
	}
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "SECRET") {
		t.Error("dashboard data leaks a token or command")
	}
}
