package recovery

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestPermanentContract(t *testing.T) {
	cause := errors.New("invalid input")
	marked := fmt.Errorf("outer: %w", Permanent(cause))
	if Permanent(nil) != nil || IsPermanent(nil) || IsPermanent(cause) {
		t.Fatal("invalid permanent classification")
	}
	if !IsPermanent(marked) || !errors.Is(marked, cause) {
		t.Fatal("wrapped cause lost")
	}
	p := Policy{Permanent: func(error) bool {
		t.Fatal("permanent marker must short-circuit custom policy")
		return false
	}}
	if d := p.Decide(1, marked, time.Unix(0, 0)); !d.Fail || !d.RetryAt.IsZero() {
		t.Fatal(d)
	}
}

func TestRetryPolicyContract(t *testing.T) {
	now := time.Unix(0, 0)
	cause := errors.New("temporary")
	p := Policy{MaxAttempts: 5, BaseDelay: time.Second, MaxDelay: 3 * time.Second}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for i, delay := range []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second} {
		d := p.Decide(i+1, cause, now)
		if d.Fail || !d.RetryAt.Equal(now.Add(delay)) {
			t.Fatalf("attempt %d: %+v", i+1, d)
		}
	}
	if d := p.Decide(5, cause, now); !d.Fail || !d.RetryAt.IsZero() {
		t.Fatal(d)
	}
	for _, invalid := range []Policy{{MaxAttempts: -1}, {BaseDelay: -1}, {BaseDelay: time.Minute, MaxDelay: time.Second}} {
		if invalid.Validate() == nil {
			t.Fatalf("invalid policy accepted: %+v", invalid)
		}
	}
}

func TestCustomRetryPolicyContract(t *testing.T) {
	now := time.Unix(0, 0)
	cause := errors.New("temporary")
	p := Policy{MaxAttempts: 4, MaxDelay: time.Second, Delay: func(attempt int, err error) time.Duration {
		if attempt != 2 || !errors.Is(err, cause) {
			t.Fatal("custom delay lost attempt or cause")
		}
		return time.Minute
	}}
	if d := p.Decide(2, cause, now); d.Fail || !d.RetryAt.Equal(now.Add(time.Second)) {
		t.Fatal(d)
	}
	p.Delay = func(int, error) time.Duration { return 0 }
	if d := p.Decide(1, cause, now); !d.Fail {
		t.Fatal(d)
	}
	p.Permanent = func(err error) bool { return errors.Is(err, cause) }
	p.Delay = func(int, error) time.Duration {
		t.Fatal("classified permanent error reached delay")
		return time.Second
	}
	if d := p.Decide(1, cause, now); !d.Fail {
		t.Fatal(d)
	}
}
