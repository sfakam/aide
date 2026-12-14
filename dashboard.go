package main

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sfathall/aide/config"
	"github.com/sfathall/aide/pty"
	"github.com/sfathall/aide/store"
	"github.com/sfathall/aide/tasks"
)

const dashboardDays = 14

// dashboard assembles the data behind the web dashboard. It copies only
// harmless fields out of the config: no tokens, prompts or commands.
type dashboard struct {
	mu        sync.RWMutex
	cfg       *config.Config
	db        *store.Store
	sched     *scheduler
	managers  map[string]*pty.Manager
	tasksPath string
	started   time.Time
}

// Reload keeps the agent list current (see watchFiles).
func (d *dashboard) Reload(cfg *config.Config) {
	d.mu.Lock()
	d.cfg = cfg
	d.mu.Unlock()
}

type spend struct {
	Today float64 `json:"today"`
	Week  float64 `json:"week"`
	Month float64 `json:"month"`
	All   float64 `json:"all"`
}

func (s *spend) add(cost float64, daysAgo int) {
	s.All += cost
	if daysAgo == 0 {
		s.Today += cost
	}
	if daysAgo < 7 {
		s.Week += cost
	}
	if daysAgo < 30 {
		s.Month += cost
	}
}

type consumer struct {
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Model      string     `json:"model"`
	Registered bool       `json:"registered"`
	Cost       spend      `json:"cost"`
	Calls      int        `json:"calls"`
	Errors     int        `json:"errors"`
	Tokens     int        `json:"tokens"`
	LastAt     *time.Time `json:"last_at"`
	Sessions   int        `json:"sessions"`
}

type dayCost struct {
	Date  string  `json:"date"`
	Cost  float64 `json:"cost"`
	Calls int     `json:"calls"`
}

type taskView struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Type         string         `json:"type"`
	Mode         string         `json:"mode"`
	Schedule     string         `json:"schedule"`
	Enabled      bool           `json:"enabled"`
	NextRun      *time.Time     `json:"next_run"`
	RunningSince *time.Time     `json:"running_since"`
	Restarts     int            `json:"restarts"`
	LastRun      *store.TaskRun `json:"last_run"`
	Runs7d       int            `json:"runs_7d"`
	Failures7d   int            `json:"failures_7d"`
}

type channelView struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type dashboardData struct {
	Version     string        `json:"version"`
	StartedAt   time.Time     `json:"started_at"`
	GeneratedAt time.Time     `json:"generated_at"`
	RecordedAt  *time.Time    `json:"recording_since"`
	Cost        spend         `json:"cost"`
	Calls       int           `json:"calls"`
	Daily       []dayCost     `json:"daily"`
	Consumers   []consumer    `json:"consumers"`
	Tasks       []taskView    `json:"tasks"`
	Channels    []channelView `json:"channels"`
}

// daysBetween counts calendar days from t to now in local time.
func daysBetween(t, now time.Time) int {
	date := func(t time.Time) time.Time {
		y, m, d := t.In(now.Location()).Date()
		return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
	}
	return int(date(now).Sub(date(t)).Hours() / 24)
}

func (d *dashboard) data(now time.Time) (any, error) {
	d.mu.RLock()
	cfg := d.cfg
	d.mu.RUnlock()

	events, err := d.db.UsageEvents()
	if err != nil {
		return nil, err
	}
	out := dashboardData{Version: version, StartedAt: d.started, GeneratedAt: now,
		Consumers: []consumer{}, Tasks: []taskView{}, Channels: []channelView{}}
	for i := dashboardDays - 1; i >= 0; i-- {
		out.Daily = append(out.Daily, dayCost{Date: now.AddDate(0, 0, -i).Format(time.DateOnly)})
	}

	byKey := map[string]*consumer{}
	get := func(kind, name string) *consumer {
		c := byKey[kind+"/"+name]
		if c == nil {
			c = &consumer{Kind: kind, Name: name}
			byKey[kind+"/"+name] = c
		}
		return c
	}
	for _, a := range cfg.Agents {
		c := get("agent", a.ID)
		c.Registered, c.Model = true, a.DefaultModel
	}
	for _, w := range cfg.Workers {
		c := get("worker", w.ID)
		c.Registered = true
		if m := d.managers[w.ID]; m != nil {
			c.Sessions = len(m.ActiveSessions())
		}
	}
	for _, e := range events {
		if out.RecordedAt == nil {
			out.RecordedAt = &e.At
		}
		ago := daysBetween(e.At, now)
		c := get(e.Source, e.Name)
		c.Cost.add(e.CostUSD, ago)
		out.Cost.add(e.CostUSD, ago)
		c.Calls++
		out.Calls++
		if e.IsError {
			c.Errors++
		}
		c.Tokens += e.InputTokens + e.OutputTokens + e.CacheReadTokens + e.CacheWriteTokens
		c.Model = cmp.Or(e.Model, c.Model)
		c.LastAt = &e.At
		if ago >= 0 && ago < dashboardDays {
			day := &out.Daily[dashboardDays-1-ago]
			day.Cost += e.CostUSD
			day.Calls++
		}
	}
	for _, c := range byKey {
		out.Consumers = append(out.Consumers, *c)
	}
	slices.SortFunc(out.Consumers, func(a, b consumer) int {
		return cmp.Or(cmp.Compare(b.Cost.Month, a.Cost.Month), strings.Compare(a.Name, b.Name))
	})

	taskCfg, err := tasks.Load(d.tasksPath)
	if err != nil {
		return nil, err
	}
	runs, err := d.db.TaskRunsSince(now.AddDate(0, 0, -30))
	if err != nil {
		return nil, err
	}
	live := d.sched.snapshot()
	for _, t := range taskCfg.Tasks {
		v := taskView{ID: t.ID, Name: t.Name, Type: cmp.Or(t.Type, "ai"), Mode: t.AgentMode,
			Schedule: t.Schedule, Enabled: t.Enabled}
		if s, ok := live[t.ID]; ok {
			v.NextRun, v.RunningSince, v.Restarts = s.next, s.since, s.restarts
		}
		for _, r := range runs {
			if r.TaskID != t.ID {
				continue
			}
			v.LastRun = &r
			if now.Sub(r.StartedAt) < 7*24*time.Hour {
				v.Runs7d++
				if r.Status != "ok" {
					v.Failures7d++
				}
			}
		}
		out.Tasks = append(out.Tasks, v)
	}
	for _, c := range cfg.Channels {
		out.Channels = append(out.Channels, channelView{ID: c.ID, Type: c.Type})
	}
	return out, nil
}
