package errcode

// Operation describes the work that could have happened before an error.
// Only explicit reads can suggest another read. The zero value is conservative.
type Operation uint8

const (
	Other Operation = iota
	Read
	Export
	TrackedExport
	Batch
	Verification
)

// Recovery is advice only. Never copy a message, argument, path or ID here.
type Recovery struct {
	Next        string `json:"next"`
	RecoverOnly bool   `json:"recover_only,omitempty"`
}

// AddRecovery uses the final public classification, including any replacement
// of a driver error by a deadline, authorization failure or cleanup error.
func (op Operation) AddRecovery(fields map[string]any) {
	code, _ := fields["code"].(Code)
	fields["recovery"] = code.Recovery(op)
}

// Recovery refines the legacy action without changing the code or retryable
// flag. In particular, contention during an export is not a safe read retry.
func (c Code) Recovery(op Operation) Recovery {
	if _, ok := actions[c]; !ok {
		return Recovery{Next: "stop"}
	}
	switch op {
	case Batch:
		return Recovery{Next: "inspect_batch"}
	case Verification:
		return Recovery{Next: "inspect_verification"}
	}
	switch c {
	case InvalidInput, InvalidProfile, PermissionDenied, ExportIncomplete, ExportUnverified:
		return Recovery{Next: actions[c]}
	case ExportConflict:
		return Recovery{Next: "inspect_outputs"}
	case Busy, Timeout, ConnectionFailed:
		if op == Read {
			return Recovery{Next: "consider_new_read"}
		}
	}
	if op == TrackedExport && c != Cancelled {
		return Recovery{Next: "recover_receipt", RecoverOnly: true}
	}
	if op == Export || op == TrackedExport {
		return Recovery{Next: "inspect_outputs"}
	}
	return Recovery{Next: "stop"}
}
