package gnmi_test

import (
	"context"
	"testing"
	"time"

	gpb "github.com/openconfig/gnmi/proto/gnmi"
	"google.golang.org/grpc"
)

// localStream is a Subscribe call inside the process, without a network: a
// test in a synctest bubble runs it on the bubble's clock, and names the
// instant of a publish by the response the server sends.
type localStream struct {
	grpc.ServerStream
	ctx   context.Context
	reqs  chan *gpb.SubscribeRequest
	resps chan *gpb.SubscribeResponse
	// onSend runs in the server's Send, before the test can read the
	// response.
	onSend func(*gpb.SubscribeResponse)
}

// subscribeLocal serves list on srv until the test ends. onSend may be nil.
func subscribeLocal(t *testing.T, srv gpb.GNMIServer, list *gpb.SubscriptionList, onSend func(*gpb.SubscribeResponse)) *localStream {
	t.Helper()
	list.Encoding = gpb.Encoding_JSON_IETF
	ctx, cancel := context.WithCancel(t.Context())
	s := &localStream{ctx: ctx, reqs: make(chan *gpb.SubscribeRequest, 1), resps: make(chan *gpb.SubscribeResponse, 64), onSend: onSend}
	s.reqs <- &gpb.SubscribeRequest{Request: &gpb.SubscribeRequest_Subscribe{Subscribe: list}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Subscribe(s)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return s
}

func (s *localStream) Context() context.Context { return s.ctx }

func (s *localStream) Send(resp *gpb.SubscribeResponse) error {
	if s.onSend != nil {
		s.onSend(resp)
	}
	select {
	case s.resps <- resp:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

func (s *localStream) Recv() (*gpb.SubscribeRequest, error) {
	select {
	case req := <-s.reqs:
		return req, nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

// next is the lines of the next notification, nil for a sync response,
// failing when none comes within wait.
func (s *localStream) next(t *testing.T, wait time.Duration) []string {
	t.Helper()
	select {
	case resp := <-s.resps:
		return lines(resp.GetUpdate())
	case <-time.After(wait):
		t.Fatal("nothing received")
		return nil
	}
}

// initial is the lines of the notifications up to the sync response.
func (s *localStream) initial(t *testing.T) []string {
	t.Helper()
	var out []string
	for {
		select {
		case resp := <-s.resps:
			if resp.GetSyncResponse() {
				return out
			}
			out = append(out, lines(resp.GetUpdate())...)
		case <-time.After(time.Minute):
			t.Fatal("no sync response")
		}
	}
}
