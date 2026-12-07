package push

import "encoding/json"

// Result labels are fixed. Provider text and device identifiers never escape.
type Result int

const (
	Accepted Result = iota
	Expired
	TransportFailure
	CredentialsFailure
	RegistrationExpired
	SenderMismatch
	PermissionDenied
	RateLimited
	ProviderFailure
	RequestRejected
	ResultCount
)

func (r Result) String() string {
	names := [...]string{"accepted", "expired", "transport_failure", "credentials_failure", "registration_expired", "sender_mismatch", "permission_denied", "rate_limited", "provider_failure", "request_rejected"}
	if r < 0 || r >= ResultCount {
		return "unknown"
	}
	return names[r]
}

func (s *Sender) observeResult(r Result) {
	if s.ObserveResult != nil {
		s.ObserveResult(r)
	}
}

func classifyResult(status int, raw []byte) Result {
	var body struct {
		Error struct {
			Details []struct {
				Type string `json:"@type"`
				Code string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &body) == nil {
		for _, detail := range body.Error.Details {
			if detail.Type != "type.googleapis.com/google.firebase.fcm.v1.FcmError" {
				continue
			}
			switch detail.Code {
			case "UNREGISTERED":
				return RegistrationExpired
			case "SENDER_ID_MISMATCH":
				return SenderMismatch
			}
		}
	}
	switch {
	case status == 401:
		return CredentialsFailure
	case status == 403:
		return PermissionDenied
	case status == 429:
		return RateLimited
	case status >= 500:
		return ProviderFailure
	default:
		return RequestRejected
	}
}
