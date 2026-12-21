package codex

import (
	"codexmobile/internal/rpc"
	"testing"
)

func TestSharedApprovalsBelongToStartingClient(t *testing.T) {
	s := setup(t, true)
	s.client.sharedHome = s.project
	s.emit(object{"method": commandRequest, "id": "foreign", "params": object{"threadId": "thread", "turnId": "other", "itemId": "cmd", "command": "desktop-only"}})
	s.emit(object{"method": "item/tool/call", "id": "unrelated", "params": object{"threadId": "thread", "turnId": "other"}})
	// The next outbound packet must be the phone request. Neither callback
	// should receive an answer or denial from our connector.
	r := s.request(rpc.Request{Op: "read", Thread: "thread"})
	s.lookup(s.thread())
	s.latest("inProgress")
	s.items(nil)
	if res := <-r; res.Error != "" || len(res.Approvals) != 0 || res.Turn != "" || res.CanSend || !res.Thread.Running {
		t.Fatalf("desktop turn exposed: %+v", res)
	}
}

func TestRejectedWriterDoesNotSubmit(t *testing.T) {
	s := setup(t, true)
	for _, try := range []string{"first", "retry"} {
		r := s.request(rpc.Request{Op: "send", Thread: "thread", Text: try})
		s.lookup(s.thread())
		s.latest("completed")
		if try == "first" {
			p := s.take("thread/resume")
			s.emit(object{"id": p.ID, "error": object{"code": -32600, "message": "thread already has an active writer"}})
			if res := <-r; res.Error == "" || res.Turn != "" {
				t.Fatalf("stale writer handling %+v", res)
			}
		} else {
			s.reply("thread/resume", s.resume())
			s.latest("completed")
			start := s.reply("turn/start", object{"turn": object{"id": "new", "status": "completed"}})
			if res := <-r; res.Error != "" || start["input"].([]any)[0].(object)["text"] != try {
				t.Fatal("unexpected retry")
			}
		}
	}
}
