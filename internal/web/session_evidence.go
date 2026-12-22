package web

import "github.com/openlinkos/beacon/internal/store"

func sessionEvidence(r store.SessionRecord) (recording, transcript store.EvidenceState) {
	recording, transcript = r.RecordingState, r.TranscriptState
	if r.Ended.IsZero() {
		if recording == "" {
			recording = store.EvidenceCapturing
		}
		if transcript == "" {
			transcript = store.EvidenceCapturing
		}
	}
	return recording, transcript
}

func (s *Server) sessionEvidenceBadge(state store.EvidenceState) badge {
	switch state {
	case store.EvidenceCapturing:
		return badge{Text: s.t("Capture pending"), Tone: "info"}
	case store.EvidenceComplete:
		return badge{Text: s.t("Recorded")}
	case store.EvidenceTruncated:
		return badge{Text: s.t("Truncated"), Tone: "warning"}
	case store.EvidenceUnavailable:
		return badge{Text: s.t("Unavailable"), Tone: "danger"}
	case store.EvidenceMetadataOnly:
		return badge{Text: s.t("Metadata only")}
	default:
		return badge{Text: s.t("Capture status unknown")}
	}
}

// transcriptHint says what a transcript lacks where its state's badge does not: no commands or output,
// or none for this kind of session.
func (s *Server) transcriptHint(r store.SessionRecord, state store.EvidenceState, empty bool) string {
	switch state {
	case store.EvidenceComplete:
		if empty {
			if r.Kind == "shell" {
				return s.t("No commands")
			}
			return s.t("No output")
		}
	case store.EvidenceMetadataOnly:
		if r.Kind == "shell" {
			return s.t("No command records from this shell: see the recording")
		}
		return s.t("No transcript for this kind of session")
	}
	return ""
}
