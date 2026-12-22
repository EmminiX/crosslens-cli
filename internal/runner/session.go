package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Doer is the one network seam. A recorded double stands in for it in every test.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// NewHTTPDoer returns the real transport. It never follows a redirect: a redirect could carry
// the key header to another host.
func NewHTTPDoer() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

const (
	maxReply       = 8 << 20
	promptOverhead = 256 // tokens added to the byte count: a token is at least one byte
	defaultTimeout = 5 * time.Minute
)

// Session is one pass, or the critique, talking to one provider through one broker. Its message
// list is its whole context, so two sessions share nothing.
type Session struct {
	Adapter   Adapter
	Doer      Doer
	Key       string
	Model     string
	Pass      string
	Ledger    *Ledger
	Broker    *Broker
	Redact    Redactor
	System    string
	Prompt    string
	MaxOutput int
	Effort    string
	Timeout   time.Duration // per request
}

type Result struct {
	Text     string // the final reply: the pass envelope or the assessments, still unvalidated
	Identity Identity
	Rounds   int
}

// Run drives the tool loop until the model gives a final reply. A refused tool request goes
// back to the model as an error result and the loop continues. A limit, a provider failure or
// a reply cut at the output limit ends the pass: it is never treated as a submission.
func (s *Session) Run(ctx context.Context) (Result, error) {
	id := Identity{Provider: s.Adapter.Name(), Configured: s.Model}
	res := Result{Identity: id}
	if s.Key == "" {
		return res, fmt.Errorf("%w: set %s", ErrProvider, s.Adapter.KeyEnv())
	}
	if s.Redact == nil {
		return res, errors.New("runner session: a redactor is required")
	}
	prompt, _ := s.Redact([]byte(s.Prompt))
	turn := Turn{Model: s.Model, System: s.System, Tools: s.Broker.Tools(), MaxOutput: s.MaxOutput, Effort: s.Effort,
		Messages: []Message{{Role: "user", Text: string(prompt)}}}
	seen, same := false, true
	for round := 1; ; round++ {
		reply, err := s.request(ctx, turn, round)
		if err != nil {
			return res, err
		}
		res.Rounds = round
		if !seen {
			seen, res.Identity.Returned = true, reply.ModelID
		} else if reply.ModelID != res.Identity.Returned {
			same = false
		}
		if !same {
			res.Identity.Returned = "" // the provider did not hold one id for the pass
		}
		switch {
		case reply.Stop == StopLength:
			return res, ErrOutputLimit
		case reply.Stop == StopEnd && strings.TrimSpace(reply.Text) == "":
			return res, fmt.Errorf("%w: empty final reply", ErrProvider)
		case reply.Stop == StopEnd:
			res.Text = reply.Text
			return res, nil
		case len(reply.Calls) == 0:
			return res, fmt.Errorf("%w: tool stop with no tool call", ErrProvider)
		}
		turn.Messages = append(turn.Messages, Message{Role: "assistant", Text: reply.Text, Calls: reply.Calls})
		var results []ToolResult
		for _, c := range reply.Calls {
			out, err := s.Broker.Call(c.Name, c.Args)
			var refusal *Error
			switch {
			case errors.As(err, &refusal) && !errors.Is(err, ErrSnapshotRead):
				results = append(results, ToolResult{CallID: c.ID, Content: "error: " + refusal.Kind, IsError: true})
			case err != nil:
				return res, err
			default:
				results = append(results, ToolResult{CallID: c.ID, Content: out})
			}
		}
		turn.Messages = append(turn.Messages, Message{Role: "user", Results: results})
	}
}

// request sends one turn: reserve the worst case, send, settle. A failed attempt that can be
// retried is retried under a new reservation, and the old one stays charged.
func (s *Session) request(ctx context.Context, turn Turn, round int) (Reply, error) {
	body, err := s.Adapter.Encode(turn)
	if err != nil {
		return Reply{}, err
	}
	for attempt := 0; ; attempt++ {
		rid, err := s.Ledger.Reserve(Request{Provider: s.Adapter.Name(), Model: s.Model, Pass: s.Pass,
			Round: round, Attempt: attempt, InputTokens: len(body) + promptOverhead, OutputLimit: turn.MaxOutput})
		if err != nil {
			return Reply{}, err
		}
		start := time.Now()
		reply, retry, wait, waited, err := s.once(ctx, body)
		if serr := s.Ledger.Settle(rid, reply.Usage, time.Since(start)); serr != nil {
			return Reply{}, serr
		}
		if err == nil {
			return reply, nil
		}
		if !retry || ctx.Err() != nil {
			return Reply{}, err
		}
		if !waited {
			wait = retryBackoff(attempt)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Reply{}, err
		case <-timer.C:
		}
	}
}

// retryBackoff is the wait before another attempt when the response has no Retry-After.
func retryBackoff(attempt int) time.Duration {
	if attempt > 2 {
		attempt = 2
	}
	return time.Second << attempt
}

// retryAfter reads Retry-After as delta-seconds or an HTTP-date. ok is false when the
// header is missing or not a delay. ponytail: waits longer than a minute are cut to one;
// raise the cap if a provider routinely asks for more.
func retryAfter(h http.Header, now time.Time) (d time.Duration, ok bool) {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 {
			return 0, true
		}
		d = time.Duration(n) * time.Second
	} else if when, err := http.ParseTime(v); err == nil {
		d = when.Sub(now)
		if d < 0 {
			d = 0
		}
	} else {
		return 0, false
	}
	if d > time.Minute {
		d = time.Minute
	}
	return d, true
}

// once sends the body. retry says whether another attempt may succeed.
// waited is true when wait came from a Retry-After header, including a zero delay.
func (s *Session) once(ctx context.Context, body []byte) (reply Reply, retry bool, wait time.Duration, waited bool, err error) {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Adapter.URL(), bytes.NewReader(body))
	if err != nil {
		return Reply{}, false, 0, false, err
	}
	req.Header = s.Adapter.Header(s.Key)
	resp, err := s.Doer.Do(req)
	if err != nil {
		return Reply{}, true, 0, false, fmt.Errorf("%w: request failed", ErrProvider) // never echo err: it could carry a header
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	switch {
	case err != nil:
		return Reply{}, true, 0, false, fmt.Errorf("%w: reply not read", ErrProvider)
	case len(data) > maxReply:
		return Reply{}, false, 0, false, fmt.Errorf("%w: reply over %d bytes", ErrProvider, maxReply)
	case resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500:
		wait, waited = retryAfter(resp.Header, time.Now())
		return Reply{}, true, wait, waited, fmt.Errorf("%w: http status %d", ErrProvider, resp.StatusCode)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return Reply{}, false, 0, false, fmt.Errorf("%w: http status %d", ErrProvider, resp.StatusCode)
	}
	reply, err = s.Adapter.Decode(data)
	if errors.Is(err, ErrModelRefusal) || errors.Is(err, ErrPauseTurn) {
		return Reply{}, false, 0, false, err // a named outcome of the provider, not a bad reply to retry
	}
	if err != nil {
		return Reply{}, true, 0, false, fmt.Errorf("%w: %v", ErrProvider, err)
	}
	return reply, false, 0, false, nil
}
