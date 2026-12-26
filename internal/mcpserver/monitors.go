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
		Status string `json:"status,omitempty" jsonschema:"only monitors in these states, comma-separated: up, down, pending, degraded, maintenance, paused, unknown"`
		Tag    string `json:"tag,omitempty" jsonschema:"only monitors with this tag (name, or name:value)"`
		Type   string `json:"type,omitempty" jsonschema:"only monitors of this type: http, browser, tcp, ping, tailscale, dns, push, postgres, mysql, sqlserver, mongodb, redis, mqtt, rabbitmq, kafka, smtp, grpc, docker, snmp, radius, game, registry, git, rdap, group"`
		Query  string `json:"q,omitempty" jsonschema:"text in the id, name, target or description"`
		Beats  int    `json:"beats,omitempty" jsonschema:"with each monitor, its latest checks, up to 50"`
	}
	getMonitorIn struct {
		ID         string `json:"id" jsonschema:"the monitor's id, as list_monitors gives it"`
		Beats      int    `json:"beats,omitempty" jsonschema:"its latest checks, up to 100; default 20"`
		Screenshot string `json:"screenshot,omitempty" jsonschema:"a browser monitor's: failure or success, to see that screenshot too, as an image: what the browser saw at its latest failed (or passed) check, from location or the newest of the locations'"`
		Location   string `json:"location,omitempty" jsonschema:"with screenshot, the probe location whose screenshot to see"`
	}
	saveMonitorIn struct {
		Monitor   map[string]any `json:"monitor" jsonschema:"the whole monitor: type, target, name, interval, retries, locations, tags, settings of its type (http, browser, tcp, ping, dns, postgres, mysql, sqlserver, mongodb, redis, mqtt, rabbitmq, kafka, smtp, grpc, docker, snmp, radius, game, registry, git, rdap; http also takes proxy_url, proxy_auth, tls_config and oauth2 with the Blackbox Exporter's fields, and ntlm (username, password_file, domain, workstation); passwords, keys and client secrets only as *_file, a file name in the probes' secrets directory; a docker monitor's target is a container's name, checked on each of its locations' own hosts, or with docker.host on a Docker host of GET /api/v1/config/docker_hosts; a tailscale monitor's target is a tailnet node, pinged from locations whose hosts are in the tailnet); without an id a new one gets one from its name"`
		IfVersion int64          `json:"if_version,omitempty" jsonschema:"the version you last saw (list_monitors returns it): refused with config.conflict when a later one is in force"`
		Note      string         `json:"note,omitempty" jsonschema:"kept with the change and shown in the alert chat; the reason when left out"`
		runArgs
	}
	deleteMonitorIn struct {
		ID   string `json:"id" jsonschema:"the monitor's id"`
		Note string `json:"note,omitempty" jsonschema:"kept with the change; the reason when left out"`
		runArgs
	}
	scheduleIn struct {
		ID          string   `json:"id,omitempty" jsonschema:"change this maintenance (its id, as get_monitor or list_monitors shows it) instead of planning one: give all of it as it should be, since what is left out goes"`
		IfVersion   int64    `json:"if_version,omitempty" jsonschema:"with id, the version you last saw: refused when it has changed since"`
		End         string   `json:"end,omitempty" jsonschema:"end this maintenance (its id, as get_monitor or list_monitors shows it) now, or call it off before it begins, instead of planning one: its monitors alert again and the status pages say so"`
		Monitors    []string `json:"monitors,omitempty" jsonschema:"the monitors the work touches, by id; required to plan"`
		StartsAt    string   `json:"starts_at,omitempty" jsonschema:"when the work begins, RFC 3339 such as 2026-11-03T02:00:00Z, within 90 days; now when left out"`
		EndsAt      string   `json:"ends_at,omitempty" jsonschema:"when a single window ends, RFC 3339, at most 7 days after it begins; for manual and recurring maintenance, when it stops (a year when left out)"`
		Title       string   `json:"title,omitempty" jsonschema:"what is done, for the public status pages; required to plan"`
		Description string   `json:"description,omitempty" jsonschema:"more for the public: what people will notice"`
		Strategy    string   `json:"strategy,omitempty" jsonschema:"once (the default: one window), manual (until ended with end), interval (every so many days), weekly, monthly or cron"`
		Interval    int      `json:"interval_days,omitempty" jsonschema:"interval: how many days apart, 1 to 365, counted from the day it starts"`
		Weekdays    []int    `json:"weekdays,omitempty" jsonschema:"weekly: 0 (Sunday) to 6"`
		DaysOfMonth []int    `json:"days_of_month,omitempty" jsonschema:"monthly: 1 to 31, or -1 for the last day"`
		StartTime   string   `json:"start_time,omitempty" jsonschema:"interval, weekly and monthly: HH:MM in the time zone"`
		Cron        string   `json:"cron,omitempty" jsonschema:"cron: five fields, minute hour day-of-month month day-of-week, such as 0 2 * * 0"`
		Minutes     int      `json:"minutes,omitempty" jsonschema:"interval, weekly, monthly and cron: how long each occurrence lasts"`
		TimeZone    string   `json:"timezone,omitempty" jsonschema:"an IANA time zone such as Asia/Shanghai; UTC when left out"`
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
		Description: "Every monitor with its state (up, down, pending, degraded, maintenance, paused, unknown), since when, why it fails and from which " +
			"locations, its last latency and 24-hour uptime, and the count of each state; with beats, its latest checks. Also the maintenance in force or to come, and how alerting stands (ready, alerts firing by severity, acknowledged, the routes to people, the chat budget). Narrow by state, tag, type and text."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listMonitorsIn) (*mcp.CallToolResult, monitors.List, error) {
			if _, err := need(ctx, "status:read", "config:write"); err != nil {
				return nil, monitors.List{}, err
			}
			return nil, ms.List(monitors.Filter{Status: in.Status, Tag: in.Tag, Type: in.Type, Query: in.Query, Beats: min(max(in.Beats, 0), 50)}), nil
		})

	registerTool(s, &mcp.Tool{Name: "get_monitor", Title: "Get a monitor", Annotations: read,
		Description: "One monitor: its settings, state, latest checks (with location, latency and reason), each location's latest result, " +
			"uptime over 24 hours, 30 days and a year, average latency, certificate and domain expiry, its recent changes of state, the " +
			"maintenance that covers it and the status pages that show it. A browser monitor's screenshots are listed with where each image is " +
			"read (status:read); with screenshot (failure or success), one is returned as an image too, so that you see what the browser saw."},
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

	registerTool(s, &mcp.Tool{Name: "save_monitor", Title: "Add or change a monitor", OutputSchema: object,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(true), IdempotentHint: true, OpenWorldHint: t(false)},
		Description: "Add a monitor, or replace one whole (read it with get_monitor first and change what you were asked to). It is checked with the whole " +
			"configuration (config.invalid says what to put right) and every probe location picks it up at once. cert_expiry_days is how many days before the certificate, or an " +
			"rdap monitor's domain, expires it warns: a new monitor that leaves it out gets 14 where it speaks TLS and 30 for a domain, and 0 turns it off. A new push monitor's token is in the " +
			"answer, shown once, with the address its job reports to (push_url) by GET or POST. Secrets for HTTP authentication, proxies, client certificates and " +
			"OAuth 2 are file names in the probes' secrets directory, never values."},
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

	registerTool(s, &mcp.Tool{Name: "delete_monitor", Title: "Remove a monitor", OutputSchema: object,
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
		Description: "Plan work on some monitors, once (a window of at most 7 days, starting within 90), until ended (manual), or recurring every so many days, weekly, monthly or by cron in a time zone: " +
			"the public status pages show it ahead of time and while it lasts, and the monitors are quiet meanwhile. Maintenance an agent or a standalone token plans is announced but quiets " +
			"nothing, so people are still paged for what breaks meanwhile. With id, change that maintenance: one in force keeps its start unless a later one is given, a monitor taken out " +
			"alerts again and one added is covered from now on. What a person planned stays quiet when you change theirs, and what you add to it is announced only; a standalone token does not change a person's. With end (a maintenance's id) and nothing else, end that maintenance now, or call it off before it begins: " +
			"its monitors alert again and the status pages say so."},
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
