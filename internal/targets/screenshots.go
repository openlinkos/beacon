package targets

// Screenshots, an addition to the probe protocol (its sixth version): a probe that checked a page in a
// browser sends the centre what the browser saw, as evidence, beside the samples it pushes. One JPEG of
// at most 1 MiB, the body of POST /api/v1/screenshots with the parameters below and Content-Type
// image/jpeg, with the probe's token (probe:write). The gateway takes it for the probe's own location
// only (the token's, whatever the request says) and only for a monitor that location checks in a
// browser, and keeps the latest of a failed check and of a passed one for each monitor and location. A
// gateway without the route answers 404, and the probe stops sending for an hour; a probe that does not
// know the route never sends. Screenshots are evidence, not results: none waits on disk for a gateway
// that cannot be reached.

// ScreenshotPath is the gateway's route for a screenshot.
const ScreenshotPath = "/api/v1/screenshots"

// The parameters of a screenshot's request: the monitor (its result's monitor label), when the check was
// made (unix milliseconds, the timestamp of its samples), whether it passed (1 or 0), why it failed (its
// reason label) and the page's status, when it had one.
const (
	ScreenshotMonitor = "monitor"
	ScreenshotAt      = "at"
	ScreenshotOK      = "ok"
	ScreenshotReason  = "reason"
	ScreenshotStatus  = "status"
)
