package channels

import (
	"slices"
	"strings"
)

// alsoAsked is what check asks of a type beyond the fields marked required, for Describe.
var alsoAsked = map[string]string{
	"slack":          "webhook_url, or with actions on a bot_token (xoxb-…), a channel_id and an app_token (xapp-…)",
	"zulip":          "a channel with a topic, or recipients (email addresses separated by commas), not both",
	"apprise_api":    "config_key, or urls for a stateless call, not both",
	"email":          "to is email addresses separated by commas",
	"mailgun":        "to is email addresses separated by commas",
	"sendgrid":       "to is email addresses separated by commas",
	"resend":         "to is email addresses separated by commas",
	"brevo":          "to is email addresses separated by commas",
	"sevenio":        "to is phone numbers separated by commas",
	"octopush":       "to is phone numbers separated by commas",
	"smsc":           "to is phone numbers separated by commas",
	"smseagle":       "to is phone numbers separated by commas",
	"46elks":         "to is one phone number such as +46700000000",
	"signal":         "recipients is phone numbers or group ids separated by commas",
	"gorush":         "device_tokens are separated by commas",
	"threema":        "from is a Threema Gateway ID (*ABCDEFG), to a Threema ID",
	"home_assistant": "service is a notify action such as mobile_app_my_phone",
	"onebot":         "target_id is a QQ number or a group number",
	"whapi":          "to is a phone number without + or a chat id",
	"waha":           "chat_id is such as 15551234567@c.us",
	"bitrix24":       "dialog_id is chat and a group chat's number, sg and a project's, or a user's number",
	"serverchan":     "send_key is a ServerChan Turbo one (SCT…)",
}

// Describe says in a line which settings and secrets a type of channel takes, for whoever writes its body by hand;
// empty for a type there is not.
func Describe(typ string) string {
	var settings, secrets []string
	for _, f := range Providers[typ] {
		var about []string
		if f.Required {
			about = append(about, "required")
		}
		switch f.Kind {
		case "choice":
			about = append(about, strings.Join(f.Choices, " or "))
		case "":
		default:
			about = append(about, f.Kind)
		}
		if f.Default != "" {
			about = append(about, f.Default+" by default")
		}
		field := f.Name
		if len(about) > 0 {
			field += " (" + strings.Join(about, ", ") + ")"
		}
		if f.Secret {
			secrets = append(secrets, field)
		} else {
			settings = append(settings, field)
		}
	}
	var out []string
	if len(settings) > 0 {
		out = append(out, "settings: "+strings.Join(settings, ", "))
	}
	if len(secrets) > 0 {
		out = append(out, "secrets: "+strings.Join(secrets, ", "))
	}
	if also := alsoAsked[typ]; also != "" {
		out = append(out, also)
	}
	return strings.Join(out, "; ")
}

// Named are the types a text names, such as "add a google chat channel".
func Named(text string) []string {
	words := " " + strings.Join(strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') }), " ") + " "
	return slices.DeleteFunc(slices.Clone(Types), func(typ string) bool {
		name := strings.ReplaceAll(typ, "_", " ")
		return !strings.Contains(words, " "+name+" ") && !strings.Contains(words, " "+strings.ReplaceAll(name, " ", "")+" ")
	})
}
