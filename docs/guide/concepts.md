# How Beacon works

## The parts {#the-parts}

<div class="bd-wrap">
<svg class="bd" viewBox="0 0 960 400" role="img" aria-labelledby="bd-title">
  <title id="bd-title">Probes, CI and Flux report to Beacon. Metrics and rules live in VictoriaMetrics and vmalert. People and agents receive alerts from Beacon and reach machines through its bastion.</title>
  <defs>
    <marker id="bd-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse" orient="auto">
      <path class="bd-line" d="M2 1.5 L8 5 L2 8.5" />
    </marker>
  </defs>
  <rect class="bd-box" x="1" y="28" width="228" height="84" rx="12" />
  <text class="bd-title" x="115" y="64" text-anchor="middle">Probes</text>
  <text class="bd-text" x="115" y="84" text-anchor="middle">beacon-probe at each location</text>
  <rect class="bd-box" x="1" y="158" width="228" height="84" rx="12" />
  <text class="bd-title" x="115" y="194" text-anchor="middle">CI, Flux</text>
  <text class="bd-text" x="115" y="214" text-anchor="middle">deployments, reconciliations</text>
  <rect class="bd-box" x="1" y="288" width="228" height="84" rx="12" />
  <text class="bd-title" x="115" y="324" text-anchor="middle">VictoriaMetrics, vmalert</text>
  <text class="bd-text" x="115" y="344" text-anchor="middle">metrics, rules</text>
  <rect class="bd-core" x="350" y="4" width="260" height="392" rx="16" />
  <text class="bd-name" x="480" y="40" text-anchor="middle">Beacon</text>
  <text class="bd-mono" x="480" y="60" text-anchor="middle">beacon serve</text>
  <rect class="bd-part" x="370" y="80" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="101" text-anchor="middle">Gateway</text>
  <text class="bd-text" x="480" y="118" text-anchor="middle">for machines · port 17006</text>
  <rect class="bd-part" x="370" y="142" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="163" text-anchor="middle">Alert routing</text>
  <text class="bd-text" x="480" y="180" text-anchor="middle">grouping, inhibition, silences</text>
  <rect class="bd-part" x="370" y="204" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="225" text-anchor="middle">Alert notifications</text>
  <text class="bd-text" x="480" y="242" text-anchor="middle">people, channels, agents</text>
  <rect class="bd-part" x="370" y="266" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="287" text-anchor="middle">API, MCP</text>
  <text class="bd-text" x="480" y="304" text-anchor="middle">people, agents · port 17001</text>
  <rect class="bd-part" x="370" y="328" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="349" text-anchor="middle">Bastion</text>
  <text class="bd-text" x="480" y="366" text-anchor="middle">SSH · port 17002</text>
  <rect class="bd-box" x="731" y="28" width="228" height="84" rx="12" />
  <text class="bd-title" x="845" y="64" text-anchor="middle">People</text>
  <text class="bd-text" x="845" y="84" text-anchor="middle">chat, phone</text>
  <rect class="bd-box" x="731" y="158" width="228" height="84" rx="12" />
  <text class="bd-title" x="845" y="194" text-anchor="middle">Agents</text>
  <text class="bd-text" x="845" y="214" text-anchor="middle">Claude Code, Codex, …</text>
  <rect class="bd-box" x="731" y="288" width="228" height="84" rx="12" />
  <text class="bd-title" x="845" y="324" text-anchor="middle">Machines</text>
  <text class="bd-text" x="845" y="344" text-anchor="middle">direct, or behind NAT</text>
  <path class="bd-line" d="M238 62 H342" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="54" text-anchor="middle">results</text>
  <path class="bd-line" d="M342 78 H238" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="94" text-anchor="middle">targets</text>
  <path class="bd-line" d="M238 200 H342" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="192" text-anchor="middle">change events</text>
  <path class="bd-line" d="M342 322 H238" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="314" text-anchor="middle">samples</text>
  <path class="bd-line" d="M238 338 H342" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="354" text-anchor="middle">alerts</text>
  <path class="bd-line" d="M618 62 H722" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="54" text-anchor="middle">notifications</text>
  <path class="bd-line" d="M722 78 H618" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="94" text-anchor="middle">acknowledge, silence</text>
  <path class="bd-line" d="M618 192 H722" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="184" text-anchor="middle">webhooks</text>
  <path class="bd-line" d="M722 208 H618" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="224" text-anchor="middle">REST, MCP, ssh</text>
  <path class="bd-line" d="M618 330 H722" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="322" text-anchor="middle">ssh</text>
</svg>
</div>

See [Architecture](../about/architecture.md) for what each part does.

## Terms {#terms}

| Term | Meaning |
| --- | --- |
| centre | The machine that runs the `beacon` service. |
| probe location | A machine that runs `beacon-probe` and checks services from where it is. |
| monitor | One thing to check: its type, target, locations, interval, and when it counts as down. |
| push monitor | A monitor for a job that must report in on time, such as a backup. |
| alert | Raised when a monitor or a rule finds a problem. Related alerts are grouped. |
| silence | Suppresses notifications of matching alerts until an end time. |
| maintenance | Planned work. Its monitors send no notifications while it lasts, and the status page announces it. |
| status page | The public page of your services' state, history, incidents and maintenance. |
| drill | A test outage, made with `beacon drill fail`. |
| machine | A server or network device enrolled in Beacon, reached directly, through a gateway, or behind NAT. |
| access rule | Who may use which machines, clusters and databases, as which accounts. |
| session | One sign-in to a machine through the bastion, with its recording. |
| vault item | A login, note, card, identity, SSH key or API credential. |
| collection | Vault items shared with people and groups. |
| role | What a person may do: viewer, user, operator or owner. |
| agent | A program a person has authorised to take over their work, such as Claude Code or Codex. |
| preset | What an agent may do: read only, user or operator, within its owner's role. |
| audit log | Who changed what, and when. |

## How an alert is handled {#how-an-alert-is-handled}

1. Probe locations check each monitor at its interval and report the result and the reason of a failure.
2. A monitor checked from several locations is down when at least two, and half of those reporting, fail it.
3. Beacon groups related alerts and waits 30 seconds for more before the first notification, 5 seconds for a critical outage. Alerts that a silence or maintenance matches send none.
4. Notifications go to the recipients and the notification channels. Healing rules run, and the agents you authorised are called.
5. A critical alert nobody acknowledges is sent as a Feishu urgent message after 10 minutes and through Pushover after 15, when these are configured. Change the times under **Monitoring › Notification rules**.
6. The alert resolves when the checks succeed.
