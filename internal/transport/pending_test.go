package transport

import (
	"testing"
	"time"
)

func TestPendingMap_registerAndDeliver(t *testing.T) {
	p := newPendingMap()
	ch := p.register(1)

	resp := &Response{Result: []byte(`"ok"`)}
	p.deliver(int64(1), resp)

	select {
	case got := <-ch:
		if string(got.Result) != `"ok"` {
			t.Errorf("unexpected result: %s", got.Result)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for deliver")
	}
}

func TestPendingMap_deliver_float64ID(t *testing.T) {
	// JSON decodes numbers as float64; deliver must normalise before lookup.
	p := newPendingMap()
	ch := p.register(42)

	p.deliver(float64(42), &Response{Result: []byte(`"hit"`)})

	select {
	case got := <-ch:
		if string(got.Result) != `"hit"` {
			t.Errorf("unexpected result: %s", got.Result)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out")
	}
}

func TestPendingMap_remove_preventsDelivery(t *testing.T) {
	p := newPendingMap()
	ch := p.register(7)
	p.remove(7)

	p.deliver(int64(7), &Response{Result: []byte(`"dropped"`)})

	select {
	case <-ch:
		t.Error("expected no delivery after remove")
	case <-time.After(50 * time.Millisecond):
		// correct — nothing delivered
	}
}

func TestPendingMap_unknownID_isNoop(t *testing.T) {
	p := newPendingMap()
	// Should not panic for an ID with no registered waiter.
	p.deliver(int64(999), &Response{Result: []byte(`"x"`)})
}

func TestPendingMap_multipleInflight(t *testing.T) {
	p := newPendingMap()
	ch1 := p.register(1)
	ch2 := p.register(2)

	p.deliver(int64(2), &Response{Result: []byte(`"two"`)})
	p.deliver(int64(1), &Response{Result: []byte(`"one"`)})

	got1 := <-ch1
	got2 := <-ch2

	if string(got1.Result) != `"one"` || string(got2.Result) != `"two"` {
		t.Errorf("misrouted: got1=%s got2=%s", got1.Result, got2.Result)
	}
}
