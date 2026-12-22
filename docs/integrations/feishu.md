# Set up the Feishu app

Alerts arrive as cards in a Feishu (or Lark) group, where the recipients acknowledge and silence them.

You need:

- permission in your Feishu or Lark organisation to create a self-built app and add it to a group, and an administrator who can approve app releases;
- a running Beacon centre. The drill in step 6 also needs a probe location that is reporting.

Use a separate app and group for testing when you already have a production app. Feishu delivers each callback to one connection, so a test instance using the production app can receive production card actions.

A group's custom bot is optional and cannot replace the app: its messages have no buttons and cannot be updated. Once set, it carries alerts of severity `info`, alerts once the app's monthly budget runs low, and the messages about what people and agents do. None of these cost API quota.

When an alert resolves, the app turns the original card green, which counts against the app budget; a custom bot sends a separate message to the original group. A failed recovery update is retried for up to seven days against the original destination. If that destination cannot be verified, the app still updates the card by message ID, and the bot sends no recovery.

| Setting | Where it is set |
| --- | --- |
| `feishu.domain` (`feishu` or `lark`), `feishu.chat_id` | **Monitoring › Notification channels**, the channel **Feishu app**: **Feishu edition**, **Alert chat ID** |
| The secrets `feishu_app_id`, `feishu_app_secret` | The same channel: **App ID**, **App secret** |
| The secrets `feishu_webhook_url`, `feishu_webhook_secret` (the optional custom bot) | **Monitoring › Notification channels**, the channel **Feishu group bot**: **Webhook URL**, **Signing secret** |
| `feishu.on_call`, the recipients (only they may act on cards; they are buzzed) | **Monitoring › Notification rules**: **Add recipient** |
| `feishu.callback`, `feishu.monthly_budget`, `feishu.webhook_keyword`, and the secrets `feishu_verification_token`, `feishu_encrypt_key` | `PATCH /api/v1/settings/alerting` only |

[System settings](../reference/config.md#feishu) says what each one means.

## 1. Create the app

1. In the [Feishu open platform](https://open.feishu.cn/app), create a **custom app** for your organisation. For Lark, use [Lark's](https://open.larksuite.com/app) and set `feishu.domain: lark`.
2. Under **Add features**, add **Bot**.
3. Under **Credentials & basic info**, note the **App ID** and **App Secret** for step 5.

## 2. Permissions

Under **Permissions & scopes**, enable:

| Permission | For |
| --- | --- |
| Send messages as an app (`im:message:send_as_bot`) | Sending cards to the alert chat |
| Read and update messages sent by the app (`im:message` or `im:message:update`) | Updating a card in place |
| Send urgent messages in app (`im:message.urgent`) | Buzzing the recipients |
| Obtain group information (`im:chat:readonly`) | Looking up the test group and its members during setup |

If the console names them differently, look for the permissions behind the APIs "send message", "update app message card" and "buzz a message in app".

## 3. Publish the app {#3-publish}

Publish a version with the Bot feature and those permissions. Include the test group's members in the app's availability scope. Wait for approval before adding the app to the group.

## 4. Prepare the test group {#4-prepare-the-test-group}

1. Create a test group and add the people who will acknowledge test alerts.
2. In the group's settings, open **Bots → Add bot** and choose the app you published.
3. In your platform's API explorer, using the **same app's** `tenant_access_token`, call [Obtain groups where the user or bot is a member](https://open.feishu.cn/document/server-docs/group/chat/list) (`GET /im/v1/chats`). Copy the test group's `chat_id` (`oc_…`).
4. With the same app selected, call [Obtain group member list](https://open.feishu.cn/document/server-docs/group/chat-member/get) (`GET /im/v1/chats/{chat_id}/members`) with `member_id_type` set to `open_id`. Copy each recipient's `member_id` (`ou_…`) for `feishu.on_call`. Feishu issues these IDs separately for each app.
5. For a custom bot, add a **custom bot** to the same group. Set its security keyword to `Beacon` or match it in `feishu.webhook_keyword`. Its webhook URL goes into the secret `feishu_webhook_url` and, if you enable signing, its signing secret into `feishu_webhook_secret`.

## 5. Start Beacon and subscribe to callbacks {#5-configure-callbacks}

As an owner, open **Monitoring › Notification rules** and choose **Add recipient** for each person, with their name and open ID (`ou_…`). Then open **Monitoring › Notification channels**, choose **Add channel**, pick **Feishu app**, fill in **Feishu edition**, **Alert chat ID**, **App ID** and **App secret**, and save. Beacon refuses the app without the chat and at least one recipient with an open ID.

Or make the same change with one REST call. `$BEACON_TOKEN` is a credential with `accounts:write` and `config:write`, such as a short-lived one from `docker exec beacon beacon token create feishu-settings -scopes accounts:write,config:write -expires 1h` (revoke it afterwards with `beacon token revoke feishu-settings`):

```bash
curl -fsS -X PATCH https://status.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' -d '{
    "if_version": 12,
    "settings": {"feishu": {"domain": "feishu", "callback": "websocket",
      "chat_id": "oc_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
      "on_call": [{"open_id": "ou_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", "name": "Alex"}],
      "monthly_budget": 10000}},
    "secrets": {"feishu_app_id": "cli_xxxxxxxxxxxxxxxx", "feishu_app_secret": "…"}
  }'
```

- `if_version` is the `version` that `GET /api/v1/settings/alerting` answers. A change made meanwhile is refused (`409 settings.conflict`), so read it again and retry.
- Use `"domain": "lark"` for Lark.
- For the custom bot, add `feishu_webhook_url` (and `feishu_webhook_secret` with signing) to `secrets`, and `webhook_keyword` under `feishu` when its keyword is not `Beacon`.
- Secrets are write-only: `configured_secrets` says only whether each is set.
- A change applies at once. One that is refused (`422 settings.invalid`) says what is wrong and changes nothing.

The callback mode is set through the REST API; the long connection is the default:

- **Long connection (recommended).** Use `"callback": "websocket"`. Allow outbound access to the Feishu or Lark platform.
- **HTTP.** Use `"callback": "http"`. Turn on encryption for the app's callbacks. Put the app's **Verification Token** in the secret `feishu_verification_token` and its **Encrypt Key** in `feishu_encrypt_key`; both are required. Feishu must be able to reach `https://status.example.com/hooks/feishu`. Beacon takes a callback only once, and only when its signed timestamp is within 5 minutes of the centre's clock, so keep the clock synchronised.

Then go to **Events & callbacks → Callback configuration** in the developer console:

1. **For a long connection**, wait for `feishu long connection ready` in `docker compose logs beacon`. Then select **Receive callbacks through a persistent connection** and save. Feishu requires the client to be online before it saves the setting. [Feishu's persistent connection guide](https://open.feishu.cn/document/event-subscription-guide/callback-subscription/step-1-choose-a-subscription-mode/configure-callback-request-address)
2. **For HTTP**, select the developer-server callback mode and save the callback URL above. Beacon must be running to answer Feishu's verification request.
3. Add **Card action** (`card.action.trigger`). Publish the new version and wait for approval before testing card actions. [Feishu's callback subscription guide](https://open.feishu.cn/document/event-subscription-guide/callback-subscription/callback-overview)

## 6. Check it {#6-check-it}

On the centre, check readiness:

```bash
curl -sS -i http://127.0.0.1:17001/readyz
```

When it returns HTTP 200 and the probe location is reporting, start the drill:

```bash
docker exec beacon beacon drill fail 15m
```

1. After three to four minutes, the **test group** receives the critical `ServiceDown` card for `drill`. Choose **View timeline** and confirm that the page shows the same alert. While the alert fires, this link opens without signing in; after it resolves, it asks for a sign-in.
2. From a recipient's Feishu account, use **Acknowledge with note** on the card. Confirm the note and their name appear on the timeline.
3. Run `docker exec beacon beacon drill off`, and confirm the same card turns green.

For phone delivery and the custom bot, follow the [separate notification drill](../guide/drills.md#verify-phone-delivery-and-handover).

If something does not work:

- **The long connection never gets ready.** Check the App ID, App Secret, domain and outbound access. With HTTP callbacks there is no long-connection log.
- **`/readyz` returns 503.** Read its `not_ready` reasons: the long connection, a recent Feishu API failure, monthly quota, or a missing rule-engine Watchdog. A token with `status:read` can also read the reasons and API usage in `alerting` from `GET /api/v1/monitors` or the MCP tool `list_monitors`.
- **A card arrives but the acknowledgement fails.** Check that `card.action.trigger` is in the published callback subscription, that the recipient's `ou_…` came from this app's member lookup, and that no other instance uses the same app.

## Quota

On the free plan, all of an organisation's custom apps share a monthly API call limit. Your console shows it (10,000 calls in 2026).

Sending a card, updating it through the API and buzzing each cost one call. A card updated by a click costs nothing.

Set `feishu.monthly_budget` to your limit (`PATCH /api/v1/settings/alerting`). The month is counted in the `timezone` setting (**System settings › General**, **Time zone**).

- From 70%, only critical alerts use the app, and the rest go to the custom bot.
- From 90%, cards are updated through the API only when an alert resolves.
- At 100%, nothing goes through the app until the month ends, and `/readyz` says so.

By default (`escalation.critical`), a critical alert nobody has acknowledged is buzzed after 10 minutes and, once Pushover is configured, sent at Pushover's emergency priority after 15. Both delays are in **Monitoring › Notification rules**: **Buzz recipients in Feishu after** and **Send to Pushover after**. Beacon uses only the in-app buzz, not phone or SMS buzzes.
