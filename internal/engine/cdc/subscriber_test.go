package cdc

import (
	"testing"
	"time"
)

func TestBroadcaster_DeliversToMatchingSubscriberOnly(t *testing.T) {
	b := NewBroadcaster(10, time.Second)
	users := b.Subscribe("users")
	all := b.Subscribe("")
	defer b.Unsubscribe(users)
	defer b.Unsubscribe(all)

	b.Publish(Event{Collection: "users", DocumentID: "u1"})
	b.Publish(Event{Collection: "orders", DocumentID: "o1"})

	select {
	case evt := <-users.Events():
		if evt.DocumentID != "u1" {
			t.Errorf("users subscriber got %q, want u1", evt.DocumentID)
		}
	default:
		t.Fatal("users subscriber got nothing, want the users event")
	}
	select {
	case evt := <-users.Events():
		t.Fatalf("users subscriber unexpectedly got a second event: %+v", evt)
	default:
	}

	gotAll := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case evt := <-all.Events():
			gotAll[evt.DocumentID] = true
		default:
			t.Fatalf("unfiltered subscriber only got %d events, want 2", i)
		}
	}
	if !gotAll["u1"] || !gotAll["o1"] {
		t.Errorf("unfiltered subscriber got %v, want both u1 and o1", gotAll)
	}
}

func TestBroadcaster_UnsubscribeClosesChannelWithNilErr(t *testing.T) {
	b := NewBroadcaster(10, time.Second)
	sub := b.Subscribe("")
	b.Unsubscribe(sub)

	_, ok := <-sub.Events()
	if ok {
		t.Fatal("Events() channel still open after Unsubscribe")
	}
	if err := sub.Err(); err != nil {
		t.Errorf("Err() = %v, want nil after a plain Unsubscribe", err)
	}
}

func TestBroadcaster_SlowConsumerIsDisconnectedAfterPauseThreshold(t *testing.T) {
	// A tiny buffer and a short pause threshold make this test fast
	// without faking time: fill the buffer, wait past the threshold,
	// publish once more to trigger the disconnect check.
	b := NewBroadcaster(1, 20*time.Millisecond)
	sub := b.Subscribe("")

	b.Publish(Event{DocumentID: "1"}) // fills the buffer (size 1)
	b.Publish(Event{DocumentID: "2"}) // buffer full: this marks "paused" starting now
	time.Sleep(40 * time.Millisecond)
	b.Publish(Event{DocumentID: "3"}) // still full, past threshold: disconnects

	// Drain the one event that did make it in before deciding the
	// subscriber was ever "slow" at all.
	select {
	case evt, ok := <-sub.Events():
		if !ok {
			t.Fatal("Events() closed before yielding the first buffered event")
		}
		if evt.DocumentID != "1" {
			t.Errorf("first buffered event = %q, want 1", evt.DocumentID)
		}
	default:
		t.Fatal("expected the first event to already be buffered")
	}

	// The channel must now be closed (disconnected) with
	// ErrSlowConsumer, and buffered-event draining must still work.
	select {
	case _, ok := <-sub.Events():
		if ok {
			t.Fatal("Events() yielded a value, want it closed after disconnect")
		}
	case <-time.After(time.Second):
		t.Fatal("Events() never closed after the pause threshold elapsed")
	}
	if err := sub.Err(); err != ErrSlowConsumer {
		t.Errorf("Err() = %v, want ErrSlowConsumer", err)
	}
}

func TestBroadcaster_RecoveredConsumerIsNotDisconnected(t *testing.T) {
	b := NewBroadcaster(1, 50*time.Millisecond)
	sub := b.Subscribe("")

	b.Publish(Event{DocumentID: "1"})
	b.Publish(Event{DocumentID: "2"}) // buffer full, marks paused

	// Drain before the pause threshold elapses.
	<-sub.Events()

	b.Publish(Event{DocumentID: "3"})
	select {
	case evt, ok := <-sub.Events():
		if !ok {
			t.Fatal("Events() closed, want the subscriber to have recovered")
		}
		if evt.DocumentID != "3" {
			t.Errorf("got %q, want 3", evt.DocumentID)
		}
	case <-time.After(time.Second):
		t.Fatal("recovered subscriber never received the next event")
	}
	if err := sub.Err(); err != nil {
		t.Errorf("Err() = %v, want nil (subscriber recovered in time)", err)
	}
}

func TestBroadcaster_PublishNeverBlocksOnASlowSubscriber(t *testing.T) {
	b := NewBroadcaster(1, time.Hour) // long threshold: never auto-disconnects during this test
	sub := b.Subscribe("")
	_ = sub

	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			b.Publish(Event{DocumentID: "x"})
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a subscriber that never drains its buffer")
	}
}
