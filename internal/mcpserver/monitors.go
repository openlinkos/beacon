package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/store"
)

// The monitor tools: list monitors with their states, read one with its checks, add or change one,
// remove one, and plan or end maintenance. They call the same methods as REST (package monitors).

// MonitorInstructions follow Instructions when the server has the monitors.
const MonitorInstructions = `Monitors are what Beacon checks (docs/reference/monitors.md): HTTP(s), a page in a real browser, TCP, ping, DNS, push (a job reports in),
registry, git, RDAP (a domain's expiry) and groups of monitors, each checked from the probe locations it names. Beacon
judges them itself: down after more failed checks in a row than the monitor's retries, from at least two locations and
half of those reporting, up on the first success. list_monitors shows each one's state and failing locations;
get_monitor its latest checks, uptime, locations and events, and a browser monitor's screenshots (screenshot: failure shows what the browser saw). save_monitor adds or changes one (pass the version you read
as if_version) and the probes pick it up at once; delete_monitor removes one. Plan work with schedule_maintenance, which
quiets the monitors it names and is shown on the status pages; schedule_maintenance with id changes it, and with end (its id) ends it early or
calls it off.`

type (
	listMonitorsIn struct {
		Status string `json:"status,omitempty" jsonschema:"only these states, comma-separated: up, down, pending, degraded, maintenance, paused, unknown"`
		Tag    string `json:"tag,omitempty" jsonschema:"only with this tag: NAME or NAME:VALUE"`
		Type   string `json:"type,omitempty" jsonschema:"only this type, such as http, tcp, push or group"`
		Query  string `json:"q,omitempty" jsonschema:"text in the id, name, target or description"`
		Beats  int    `json:"beats,omitempty" jsonschema:"also each one's latest checks, up to 50"`
	}
	getMonitorIn struct {
		ID         string `json:"id" jsonschema:"as list_monitors gives it"`
		Beats      int    `json:"beats,omitempty" jsonschema:"how many of its latest checks, up to 100; default 20"`
		Screenshot string `json:"screenshot,omitempty" jsonschema:"failure or success: a browser monitor's screenshot of its latest failed or passed check"`
		Location   string `json:"location,omitempty" jsonschema:"with screenshot: from this location; the newest when left out"`
	}
	saveMonitorIn struct {
		Monitor   map[string]any `json:"monitor" jsonschema:"the whole monitor: type, target, name, interval, retries, locations, tags, and its type's settings under the type's name (http, dns, postgres, …). search_api with PUT /api/v1/monitors/{id} describes every type and field. A new one without an id gets one from its name"`
		IfVersion int64          `json:"if_version,omitempty" jsonschema:"the version you last saw, from list_monitors: refused with config.conflict when a later one is in force"`
		Note      string         `json:"note,omitempty" jsonschema:"kept with the change and shown in the alert chat; the reason when left out"`
		runArgs
	}
	deleteMonitorIn struct {
		ID   string `json:"id" jsonschema:"the monitor's id"`
		Note string `json:"note,omitempty" jsonschema:"kept with the change; the reason when left out"`
		runArgs
	}
	scheduleIn struct {
		ID          string   `json:"id,omitempty" jsonschema:"change this maintenance (its id, from get_monitor or list_monitors): give all of it, since what is left out goes"`
		IfVersion   int64    `json:"if_version,omitempty" jsonschema:"with id, the version you last saw: refused when it changed since"`
		End         string   `json:"end,omitempty" jsonschema:"end this maintenance (its id); alone"`
		Monitors    []string `json:"monitors,omitempty" jsonschema:"their ids; required to plan"`
		StartsAt    string   `json:"starts_at,omitempty" jsonschema:"RFC 3339, such as 2026-11-03T02:00:00Z; now when left out"`
		EndsAt      string   `json:"ends_at,omitempty" jsonschema:"once: when it ends, RFC 3339; manual and recurring: when it stops, a year when left out"`
		Title       string   `json:"title,omitempty" jsonschema:"what is done, for the public status pages; required to plan"`
		Description string   `json:"description,omitempty" jsonschema:"what people will notice, for the public"`
		Strategy    string   `json:"strategy,omitempty" jsonschema:"once (the default), manual, interval, weekly, monthly or cron"`
		Interval    int      `json:"interval_days,omitempty" jsonschema:"interval: 1 to 365 days apart, from the day it starts"`
		Weekdays    []int    `json:"weekdays,omitempty" jsonschema:"weekly: 0 (Sunday) to 6"`
		DaysOfMonth []int    `json:"days_of_month,omitempty" jsonschema:"monthly: 1 to 31, or -1 for the last day"`
		StartTime   string   `json:"start_time,omitempty" jsonschema:"interval, weekly and monthly: HH:MM in timezone"`
		Cron        string   `json:"cron,omitempty" jsonschema:"cron: five fields, such as 0 2 * * 0"`
		Minutes     int      `json:"minutes,omitempty" jsonschema:"recurring: how long each lasts"`
		TimeZone    string   `json:"timezone,omitempty" jsonschema:"such as Asia/Shanghai; UTC when left out"`
		runArgs
	}
)

func parseTime(field, s string) (time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, fmt.Errorf("%s is a time in RFC 3339, such as 2026-11-03T02:00:00Z", field)
	}
	return t, nil
}

// monitorError says a monitor error with its code first, as REST answers it.
func monitorError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, monitors.ErrNotFound):
		return fmt.Errorf("monitor.not_found: %w", err)
	case errors.Is(err, configdb.ErrConflict):
		return fmt.Errorf("config.conflict: %w", err)
	case errors.Is(err, configdb.ErrInvalid):
		return fmt.Errorf("config.invalid: %w", err)
	case errors.Is(err, configdb.ErrMachineScope):
		return fmt.Errorf("auth.scope: %w", err)
	case errors.Is(err, bridge.ErrUnrecorded):
		return fmt.Errorf("audit.not_recorded: %w", err)
	case errors.Is(err, monitors.ErrUnavailable):
		return fmt.Errorf("monitor.unavailable: %w", err)
	}
	return err
}

// screenshotResult is get_monitor's answer with a screenshot's image: the monitor as JSON text, as the
// answer always has it, then the JPEG of kind from location, or the newest of the locations'.
func screenshotResult(ms *monitors.Service, d monitors.Detail, kind, location string) (*mcp.CallToolResult, error) {
	if kind != store.ScreenshotFailure && kind != store.ScreenshotSuccess {
		return nil, errors.New("bad_input: screenshot is failure or success")
	}
	if d.Type != monitor.TypeBrowser {
		return nil, fmt.Errorf("bad_input: %s is a %s monitor; only a browser monitor has screenshots", d.ID, d.Type)
	}
	var pick *bridge.ScreenshotView
	for i, v := range d.Screenshots {
		if v.Kind == kind && (location == "" && (pick == nil || v.At.After(pick.At)) || v.Location == location) {
			pick = &d.Screenshots[i]
		}
	}
	if pick == nil {
		where := "any location"
		if location != "" {
			where = location
		}
		return nil, fmt.Errorf("screenshot.not_found: %s has no screenshot of a %s from %s", d.ID, kind, where)
	}
	shot, err := ms.Screenshot(d.ID, pick.Location, kind)
	if err != nil {
		return nil, fmt.Errorf("screenshot.not_found: %w", err)
	}
	text, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: string(text)},
		&mcp.ImageContent{MIMEType: "image/jpeg", Data: shot.Data},
	}}, nil
}

// changing is who changes the configuration, for the run and the reason args give, as both packages name them.
func changing(ctx context.Context, args runArgs) (bridge.Actor, configdb.Actor, error) {
	p, err := needPrincipal(ctx, "config:write")
	if err != nil {
		return bridge.Actor{}, configdb.Actor{}, err
	}
	who, err := actorOf(ctx, p)
	if err == nil {
		who, err = withRun(who, args)
	}
	return who, configdb.Actor{Name: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Principal: &p}, err
}

func addMonitorTools(s *mcp.Server, b *bridge.Bridge, ms *monitors.Service) {
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)}

	registerTool(s, &mcp.Tool{Name: "list_monitors", Title: "List monitors", Annotations: read,
		Description: "Every monitor with its state, since when, why it fails and from which locations, its last latency and 24-hour uptime, and the count of each state. Also the " +
			"maintenance in force or to come, and how alerting stands: ready, alerts firing by severity, the routes to people, the chat budget."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listMonitorsIn) (*mcp.CallToolResult, monitors.List, error) {
			if _, err := need(ctx, "status:read", "config:write"); err != nil {
				return nil, monitors.List{}, err
			}
			return nil, ms.List(monitors.Filter{Status: in.Status, Tag: in.Tag, Type: in.Type, Query: in.Query, Beats: min(max(in.Beats, 0), 50)}), nil
		})

	registerTool(s, &mcp.Tool{Name: "get_monitor", Title: "Get a monitor", Annotations: read,
		Description: "One monitor: its settings, state, latest checks, each location's latest result, uptime over 24 hours, 30 days and a year, average latency, certificate and domain " +
			"expiry, recent changes of state, the maintenance that covers it and the status pages that show it. A browser monitor's screenshots are listed; with screenshot, one " +
			"is answered as an image, so that you see what the browser saw."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in getMonitorIn) (*mcp.CallToolResult, monitors.Detail, error) {
			if _, err := need(ctx, "status:read", "config:write"); err != nil {
				return nil, monitors.Detail{}, err
			}
			beats := in.Beats
			if beats == 0 {
				beats = 20
			}
			d, err := ms.Get(in.ID, beats)
			if err != nil || in.Screenshot == "" {
				if err == nil && in.Location != "" {
					return nil, d, errors.New("bad_input: location chooses whose screenshot to see; give screenshot too")
				}
				return nil, d, monitorError(err)
			}
			res, err := screenshotResult(ms, d, in.Screenshot, in.Location)
			return res, d, err
		})

	registerTool(s, &mcp.Tool{Name: "save_monitor", Title: "Add or change a monitor",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(true), IdempotentHint: true, OpenWorldHint: t(false)},
		Description: "Add a monitor, or replace one whole: read it with get_monitor and change what you were asked to. config.invalid says what to put right; every probe location picks " +
			"it up at once. A new push monitor's token is in the answer, shown once, with push_url, where its job reports by GET or POST. cert_expiry_days warns that many days " +
			"before the certificate, or an rdap monitor's domain, expires: a new monitor that leaves it out gets 14 where it speaks TLS and 30 for a domain, and 0 turns it off. " +
			"Passwords, keys and client secrets are file names in the probes' secrets directory (*_file), never values."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in saveMonitorIn) (*mcp.CallToolResult, monitors.Saved, error) {
			actor, who, err := changing(ctx, in.runArgs)
			if err != nil {
				return nil, monitors.Saved{}, err
			}
			note := cmp.Or(in.Note, in.Reason)
			var m monitor.Monitor
			raw, _ := json.Marshal(in.Monitor)
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&m); err != nil {
				return nil, monitors.Saved{}, fmt.Errorf("bad_input: not a monitor: %w", err)
			}
			if _, exists := ms.Config.Monitor(strings.TrimSpace(m.ID)); m.ID != "" && exists {
				out, err := ms.Replace(ctx, who, m.ID, m, note, in.IfVersion)
				return nil, out, monitorError(err)
			}
			out, err := ms.Create(ctx, who, actor, m, note)
			return nil, out, monitorError(err)
		})

	registerTool(s, &mcp.Tool{Name: "delete_monitor", Title: "Remove a monitor",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(true), IdempotentHint: true, OpenWorldHint: t(false)},
		Description: "Remove a monitor: the probes stop checking it, its alerts resolve and a push monitor's token is revoked. The change is in the history and can be reverted."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deleteMonitorIn) (*mcp.CallToolResult, store.ConfigChange, error) {
			_, who, err := changing(ctx, in.runArgs)
			if err != nil {
				return nil, store.ConfigChange{}, err
			}
			ch, err := ms.Delete(ctx, who, []string{in.ID}, cmp.Or(in.Note, in.Reason))
			return nil, ch, monitorError(err)
		})

	registerTool(s, &mcp.Tool{Name: "schedule_maintenance", Title: "Plan maintenance",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(false), OpenWorldHint: t(false)},
		Description: "Plan work on monitors: once (at most 7 days, starting within 90), until ended (manual), or recurring. The public status pages show it ahead of time and while it " +
			"lasts, and a person's quiets the monitors meanwhile. What an agent or a standalone token plans is announced but quiets nothing: people are still paged. With id, " +
			"change that maintenance: one in force keeps its start unless a later one is given, and a monitor taken out alerts again. What a person planned stays quiet when you " +
			"change it, and what you add to it is announced only; a standalone token does not change a person's. With end alone, end one now, or call it off."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in scheduleIn) (*mcp.CallToolResult, store.Maintenance, error) {
			who, err := acting(ctx, in.runArgs, "maintenance:write")
			if err != nil {
				return nil, store.Maintenance{}, err
			}
			if in.End != "" {
				if len(in.Monitors) > 0 || in.Title != "" || in.StartsAt != "" || in.EndsAt != "" || in.Strategy != "" || in.ID != "" {
					return nil, store.Maintenance{}, errors.New("bad_input: end ends a maintenance: give its id alone, or plan one without end")
				}
				m, err := b.EndMaintenance(ctx, in.End, who)
				return nil, m, maintenanceError(err)
			}
			if len(in.Monitors) == 0 || strings.TrimSpace(in.Title) == "" {
				return nil, store.Maintenance{}, errors.New("bad_input: to plan or change maintenance give monitors and a title; to end one, end")
			}
			start, err := parseTime("starts_at", in.StartsAt)
			if err != nil {
				return nil, store.Maintenance{}, err
			}
			end, err := parseTime("ends_at", in.EndsAt)
			if err != nil {
				return nil, store.Maintenance{}, err
			}
			mi := bridge.MaintenanceInput{Services: in.Monitors, StartsAt: start, EndsAt: end, Title: in.Title, Description: in.Description}
			if in.Strategy != "" && in.Strategy != store.MaintenanceOnce {
				mi.Schedule = &store.MaintenanceSchedule{Strategy: in.Strategy, IntervalDays: in.Interval, Weekdays: in.Weekdays, DaysOfMonth: in.DaysOfMonth,
					StartTime: in.StartTime, Cron: in.Cron, Minutes: in.Minutes, TimeZone: in.TimeZone}
			}
			if in.ID != "" {
				m, err := b.UpdateMaintenance(ctx, in.ID, who, mi, in.IfVersion)
				return nil, m, maintenanceError(err)
			}
			m, err := b.ScheduleMaintenance(ctx, who, mi)
			return nil, m, err
		})
}

// maintenanceError names a refusal by REST's code for it.
func maintenanceError(err error) error {
	for code, is := range map[string]error{"maintenance.not_found": bridge.ErrNoMaintenance, "maintenance.ended": bridge.ErrMaintenanceEnded,
		"maintenance.changed": bridge.ErrMaintenanceChanged, "maintenance.by_person": bridge.ErrPersonsMaintenance} {
		if errors.Is(err, is) {
			return fmt.Errorf("%s: %w", code, err)
		}
	}
	return err
}
