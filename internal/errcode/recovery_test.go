package errcode

import "testing"

func TestErrorRecoveryBoundaries(t *testing.T) {
	if Cancelled.Recovery(TrackedExport).Next != "inspect_outputs" || PermissionDenied.Recovery(TrackedExport).Next != "check_permissions" {
		t.Fatal("cancellation or denial must not solicit a receipt lookup")
	}
	for _, code := range []Code{Busy, Timeout, ConnectionFailed} {
		if code.Recovery(Read).Next != "consider_new_read" || code.Recovery(Export).Next != "inspect_outputs" ||
			code.Recovery(Other).Next != "stop" || code.Recovery(Operation(255)).Next != "stop" {
			t.Errorf("recovery lost operation context for %s", code)
		}
	}
	for _, op := range []Operation{Other, Read, Export, TrackedExport, Batch, Verification} {
		if got := Code("private_value").Recovery(op); got != (Recovery{Next: "stop"}) {
			t.Errorf("unexpected recovery for unknown code: %+v", got)
		}
		for _, code := range Codes() {
			got := code.Recovery(op)
			if got.Next == "" || got.Next == "consider_new_read" && op != Read ||
				got.RecoverOnly != (got.Next == "recover_receipt") || got.RecoverOnly && op != TrackedExport {
				t.Errorf("unsafe recovery for %s/%d: %+v", code, op, got)
			}
		}
	}
}
