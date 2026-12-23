package session

import (
	"context"
	"slices"
	"sync"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// TestReplyIsRecordedInOrder sends a push, a reply and another push, and
// checks the reply is recorded between the two, and before the call returns.
func TestReplyIsRecordedInOrder(t *testing.T) {
	for _, tt := range []struct {
		name string
		call func(context.Context, *Session) error
	}{
		{"Call", func(ctx context.Context, s *Session) error { _, err := s.Call(ctx, lookup("x")); return err }},
		{"Send", func(ctx context.Context, s *Session) error {
			wait, err := s.Send(ctx, lookup("x"))
			if err != nil {
				return err
			}
			_, err = wait(ctx)
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var did []string
			add := func(what string) {
				mu.Lock()
				defer mu.Unlock()
				did = append(did, what)
			}
			f := newFakeServer()
			f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
				c.push(at(1)...)
				answerLookups(c, m)
				c.push(at(2)...)
			}
			cfg := testConfig(f)
			second := make(chan struct{})
			cfg.OnChanges = func(changes []*flarefsv1.Change) {
				add("push " + seqs(changes))
				if seqs(changes) == "2" {
					close(second)
				}
			}
			s := open(t, cfg)
			if err := tt.call(WithRecord(t.Context(), func(r *flarefsv1.Reply) {
				if r.GetLookup() == nil {
					t.Errorf("recorded %v", r)
				}
				add("reply")
			}), s); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			recorded := slices.Contains(did, "reply")
			mu.Unlock()
			if !recorded {
				t.Error("the call returned before its reply was recorded")
			}
			<-second
			mu.Lock()
			defer mu.Unlock()
			if want := []string{"push 1", "reply", "push 2"}; !slices.Equal(did, want) {
				t.Errorf("did %v, want %v", did, want)
			}
		})
	}
}

// TestRefusalIsNotRecorded checks that a refused call records nothing.
func TestRefusalIsNotRecorded(t *testing.T) {
	f := newFakeServer()
	f.onCall = func(c *fakeConn, m *flarefsv1.ClientMessage) {
		c.reply(&flarefsv1.Reply{Id: m.GetId(), Result: &flarefsv1.Reply_Error{Error: &flarefsv1.Error{Code: flarefsv1.Code_CODE_NOT_FOUND}}})
	}
	s := open(t, testConfig(f))
	ctx := WithRecord(t.Context(), func(r *flarefsv1.Reply) { t.Errorf("recorded %v", r) })
	if _, err := s.Call(ctx, lookup("x")); err == nil {
		t.Error("the call wasn't refused")
	}
}

// TestRenewAheadOfACallIsNotRecorded checks that a Renew sent just ahead of
// a call isn't taken for the call's reply.
func TestRenewAheadOfACallIsNotRecorded(t *testing.T) {
	s, tokens, _, _ := renewSetup(t, nil)
	tokens.set("t2", nil)
	var got []*flarefsv1.Reply
	if _, err := s.Call(WithRecord(t.Context(), func(r *flarefsv1.Reply) { got = append(got, r) }), lookup("x")); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].GetLookup() == nil {
		t.Errorf("recorded %v, want the lookup's reply alone", got)
	}
}
