package targets

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCollection(t *testing.T) {
	d := DefaultCollection()
	if err := d.Check(); err != nil {
		t.Fatalf("the built-in default: %v", err)
	}
	if d.IntervalSeconds != 15 || !d.Plugins["processes"] || d.Plugins["systemd"] || len(d.Plugins) != len(CollectionPlugins) {
		t.Errorf("the built-in default: %+v", d)
	}
	// the form collectors are sent
	b, err := json.Marshal(Collection{IntervalSeconds: 15, Plugins: map[string]bool{"cpu": true},
		Processes: []Process{{Name: "nginx", Comm: "nginx"}}, Security: &Security{Logins: true, Files: []string{"/etc/passwd"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"interval_seconds":15,"plugins":{"cpu":true},"processes":[{"name":"nginx","comm":"nginx","cmdline":""}],"security":{"logins":true,"processes":false,"ports":false,"files":["/etc/passwd"]}}`
	if string(b) != want {
		t.Errorf("as JSON:\n%s\nwant\n%s", b, want)
	}

	ok := func(change func(*Collection)) Collection {
		c := DefaultCollection()
		change(&c)
		return c
	}
	many := make([]Process, 51)
	for i := range many {
		many[i] = Process{Name: fmt.Sprintf("p%d", i), Comm: "p"}
	}
	files := make([]string, 101)
	for i := range files {
		files[i] = fmt.Sprintf("/etc/f%d", i)
	}
	for why, c := range map[string]Collection{
		"an interval under 5 s":      ok(func(c *Collection) { c.IntervalSeconds = 4 }),
		"an interval over 300 s":     ok(func(c *Collection) { c.IntervalSeconds = 301 }),
		"a plugin nobody knows":      ok(func(c *Collection) { c.Plugins["gpu"] = true }),
		"a process without a name":   ok(func(c *Collection) { c.Processes = []Process{{Comm: "nginx"}} }),
		"a process name with spaces": ok(func(c *Collection) { c.Processes = []Process{{Name: "my app", Comm: "app"}} }),
		"a process nothing selects":  ok(func(c *Collection) { c.Processes = []Process{{Name: "nginx"}} }),
		"a process named twice": ok(func(c *Collection) {
			c.Processes = []Process{{Name: "nginx", Comm: "nginx"}, {Name: "nginx", Cmdline: "nginx: master"}}
		}),
		"more than 50 processes": ok(func(c *Collection) { c.Processes = many }),
		"a relative file":        ok(func(c *Collection) { c.Security.Files = []string{"etc/passwd"} }),
		"a file with ..":         ok(func(c *Collection) { c.Security.Files = []string{"/etc/../root/.ssh"} }),
		"more than 100 files":    ok(func(c *Collection) { c.Security.Files = files }),
		"a long command line": ok(func(c *Collection) {
			c.Processes = []Process{{Name: "x", Cmdline: strings.Repeat("a", 2000)}}
		}),
	} {
		if err := c.Check(); err == nil {
			t.Errorf("%s was taken", why)
		}
	}
	for why, c := range map[string]Collection{
		"the bounds":          ok(func(c *Collection) { c.IntervalSeconds = 5 }),
		"the upper bound":     ok(func(c *Collection) { c.IntervalSeconds = 300 }),
		"processes and files": ok(func(c *Collection) { c.Processes, c.Security.Files = many[:CollectionProcessesMax], files[:CollectionFilesMax] }),
		"no plugins named":    {IntervalSeconds: 15},
	} {
		if err := c.Check(); err != nil {
			t.Errorf("%s: %v", why, err)
		}
	}
	// what is left out is as the default has it, and what is named stays
	f := Collection{IntervalSeconds: 60, Plugins: map[string]bool{"cpu": false, "systemd": true}}.Filled()
	if f.Plugins["cpu"] || !f.Plugins["systemd"] || !f.Plugins["memory"] || len(f.Plugins) != len(CollectionPlugins) || f.IntervalSeconds != 60 {
		t.Errorf("filled: %+v", f)
	}
}
