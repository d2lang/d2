package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
)

func TestSequenceActorReplyClearsActivationEndpoint(t *testing.T) {
	for name, tt := range map[string]struct {
		input string
		gap   float64
	}{
		"activation to actor": {`Client -> API.job: Request {vertical-gap: 24; target-arrowhead: ticket}
API -> Client: ACK`, 24},
		"actor to activation": {`Client -> API: Request {vertical-gap: 24; target-arrowhead: ticket}
API.job -> Client: ACK`, 24},
		"overlapping deliveries": {`Origin; App; Cache
Origin -> App.pending: Load {height: 120; vertical-gap: -30; target-arrowhead: 100 ms}
Cache -> App.pending: Hit {height: 40; vertical-gap: 0}
App -> Origin: ACK`, 10},
	} {
		t.Run(name, func(t *testing.T) {
			es := messages(compile(t, tt.input))
			call := d2exporter.ToConnection(es[0], nil)
			reply := d2exporter.ToConnection(es[len(es)-1], nil)
			received, sent := call.Route[1].Y, reply.Route[0].Y
			if sent-received != tt.gap {
				t.Fatalf("reply gap changed from %v to %v", tt.gap, sent-received)
			}
			label := call.GetArrowheadLabelPosition(true)
			if label.Y+float64(call.DstLabel.LabelHeight) >= received || reply.GetLabelTopLeft().Y <= sent {
				t.Fatal("short reply must leave the endpoint label above the call and its caption below the reply")
			}
		})
	}
}

func TestSequenceActivationReplyWithRoomBeforeAndAfter(t *testing.T) {
	es := messages(compile(t, `Client -> API: Start {vertical-gap: 100}
Client -> API.job: Request {vertical-gap: 24; target-arrowhead: ticket}
API -> Client: ACK {vertical-gap: 100}
API -> Client: Done`))
	if es[1].SequenceEndpointSide != "top" {
		t.Fatal("the wide outer gaps leave room for the request tag above the wire")
	}
}

func TestSequenceActivationReplyBetweenCloseMessages(t *testing.T) {
	es := messages(compile(t, `A -> B.x: Call {height: 80; vertical-gap: 16; source-arrowhead: sent}
B -> A: ACK {vertical-gap: 16}
B -> A: Next`))
	ack := d2exporter.ToConnection(es[1], nil)
	if ack.GetLabelTopLeft().Y+float64(ack.LabelHeight) >= es[2].Route[0].Y {
		t.Fatal("the next wire must stay clear of the reply caption")
	}

	es = messages(compile(t, `A -> B.x: Call {vertical-gap: 16; source-arrowhead: sent}
B -> A: ACK {height: 60; vertical-gap: 16; source-arrowhead: yes}
A.k -> B: Next`))
	ack = d2exporter.ToConnection(es[1], nil)
	if ack.GetArrowheadLabelPosition(false).Y <= es[0].Route[0].Y {
		t.Fatal("the reply tag must stay below the previous wire")
	}
}
