package config

import "testing"

func TestOnCallInTelegramAndSlack(t *testing.T) {
	cfg := Defaults()
	cfg.Feishu.ChatID = "oc_1"
	cfg.Feishu.OnCall = []OnCaller{{OpenID: "ou_a", Name: "Alice", TelegramID: "1001", SlackID: "U0ALICE"}, {Name: "Bob", TelegramID: "1002"}, {Name: "Carol", SlackID: "W0CAROL"}}
	c, err := Compile(cfg, Secrets{FeishuAppID: "cli_x", FeishuAppSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ chat, id, name string }{{"feishu", "ou_a", "Alice"}, {"telegram", "1001", "Alice"}, {"slack", "U0ALICE", "Alice"},
		{"telegram", "1002", "Bob"}, {"slack", "W0CAROL", "Carol"}, {"slack", "1002", ""}, {"telegram", "U0ALICE", ""}, {"telegram", "", ""}} {
		p, ok := c.OnCallerIn(x.chat, x.id)
		if ok != (x.name != "") || p.Name != x.name {
			t.Errorf("%s %s: %+v %v", x.chat, x.id, p, ok)
		}
	}
	if len(c.OnCallByID) != 1 {
		t.Errorf("only people with an open_id act on Feishu's cards: %v", c.OnCallByID)
	}
	for name, people := range map[string][]OnCaller{
		"no id":               {{Name: "Dan"}},
		"bad telegram id":     {{Name: "Dan", TelegramID: "@dan"}},
		"bad slack id":        {{Name: "Dan", SlackID: "dan"}},
		"telegram id twice":   {{Name: "Dan", TelegramID: "7"}, {Name: "Eve", TelegramID: "7"}},
		"slack id twice":      {{Name: "Dan", SlackID: "U77"}, {Name: "Eve", SlackID: "U77"}},
		"no name":             {{TelegramID: "7"}},
		"app without open_id": {{Name: "Dan", TelegramID: "7"}},
	} {
		cfg := Defaults()
		cfg.Feishu.ChatID = "oc_1"
		cfg.Feishu.OnCall = people
		sec := Secrets{}
		if name == "app without open_id" {
			sec.FeishuAppID, sec.FeishuAppSecret = "cli_x", "s"
		}
		if _, err := Compile(cfg, sec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// without the app, people on call in Telegram or Slack alone are enough
	cfg = Defaults()
	cfg.Feishu.OnCall = []OnCaller{{Name: "Bob", TelegramID: "1002"}}
	if _, err := Compile(cfg, Secrets{}); err != nil {
		t.Errorf("on call in Telegram alone: %v", err)
	}
}
