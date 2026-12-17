// Package signal sends Signal messages through an externally managed
// signal-cli daemon, started with "signal-cli -a ACCOUNT daemon --http=ADDR",
// over its HTTP JSON-RPC 2.0 API. RunFoundry never starts, installs or
// distributes signal-cli.
package signal

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

const (
	// maxResponseBytes bounds one daemon response.
	maxResponseBytes = 8 << 20
	// requestTimeout bounds one daemon request when the caller sets no
	// shorter deadline.
	requestTimeout = 60 * time.Second
	// maxGroups bounds one group listing.
	maxGroups = 1000
)

// The environment variables that configure Signal, read by package config;
// errors name them.
const (
	EnvURL     = "SIGNAL_CLI_URL"
	EnvAccount = "SIGNAL_CLI_ACCOUNT"
)

// setupHelp tells the user how to connect Signal.
const setupHelp = "start signal-cli with \"signal-cli -a +NUMBER daemon --http=127.0.0.1:8080\", set " + EnvURL +
	" (such as http://127.0.0.1:8080) and optionally " + EnvAccount + ", then restart the app"

// Client implements ports.Signal with signal-cli's HTTP JSON-RPC API.
type Client struct {
	// base is the parsed daemon address; nil when err is set.
	base    *url.URL
	account string
	// err is why the configuration is unusable, reported on use.
	err  error
	http *http.Client
	// ids numbers JSON-RPC requests, so each response is matched to its
	// request.
	ids atomic.Int64
}

var _ ports.Signal = (*Client)(nil)

// New returns a client for the daemon at rawURL. account may be empty, which
// leaves the account to a single-account daemon.
func New(rawURL, account string) *Client {
	c := &Client{
		account: strings.TrimSpace(account),
		http: &http.Client{
			Timeout: requestTimeout,
			// A redirect could send the message somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	c.base, c.err = parseURL(strings.TrimSpace(rawURL))
	if c.err == nil && c.account != "" && !entity.ValidSignalAccount(c.account) {
		c.base, c.err = nil, fmt.Errorf("%w: %s must be a phone number in international form such as +15551234567", entity.ErrSignalUnavailable, EnvAccount)
	}
	return c
}

func parseURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, fmt.Errorf("%w: Signal is not connected; %s", entity.ErrSignalUnavailable, setupHelp)
	}
	base, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		(base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("%w: %s must be an http or https address such as http://127.0.0.1:8080", entity.ErrSignalUnavailable, EnvURL)
	}
	return base, nil
}

func (c *Client) Configured() error { return c.err }

func (c *Client) Account() string { return c.account }

func (c *Client) Check(ctx context.Context) error {
	if c.err != nil {
		return c.err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint("/api/v1/check"), nil)
	if err != nil {
		return err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return transportError(err, false)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: the signal-cli daemon answered HTTP %d to its health check; check %s", entity.ErrSignalUnavailable, response.StatusCode, EnvURL)
	}
	return nil
}

type group struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	IsMember    bool              `json:"isMember"`
	IsBlocked   bool              `json:"isBlocked"`
	Members     []json.RawMessage `json:"members"`
}

func (c *Client) ListGroups(ctx context.Context) ([]entity.SignalGroup, error) {
	var listed []group
	if err := c.call(ctx, "listGroups", c.params(nil), &listed, false); err != nil {
		return nil, err
	}
	groups := make([]entity.SignalGroup, 0, len(listed))
	for _, g := range listed {
		if !g.IsMember || g.IsBlocked || !entity.ValidSignalGroupID(g.ID) {
			continue
		}
		groups = append(groups, entity.SignalGroup{ID: g.ID, Name: g.Name, Description: g.Description, MemberCount: len(g.Members)})
	}
	slices.SortFunc(groups, func(a, b entity.SignalGroup) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	if len(groups) > maxGroups {
		groups = groups[:maxGroups]
	}
	return groups, nil
}

// sendResult is signal-cli's answer to "send": the message timestamp (Unix
// milliseconds) and one result per recipient, such as
// {"timestamp":1781600000000,"results":[{"recipientAddress":{...},"type":"SUCCESS"}]}.
type sendResult struct {
	Timestamp int64             `json:"timestamp"`
	Results   []recipientResult `json:"results"`
}

// minTimestamp is 2015-01-01 and maxTimestamp 2286-11-20 in Unix
// milliseconds: a send timestamp outside them is not a real one (zero,
// seconds, or micro- or nanoseconds instead of milliseconds).
const (
	minTimestamp = 1420070400000
	maxTimestamp = 9999999999999
)

// recipientResult is the outcome for one recipient, such as
// {"recipientAddress":{"number":"+1555..."},"type":"SUCCESS"}. Only the type
// is read, so recipients never reach errors or logs.
type recipientResult struct {
	Type string `json:"type"`
}

// resultSuccess is the type of a recipient the message was sent to.
const resultSuccess = "SUCCESS"

// failureTypes are the types signal-cli (0.11 to 0.13) reports for a
// recipient the message was not sent to. Any other type, or none, is not
// understood, so it cannot prove the message failed.
var failureTypes = map[string]bool{
	"NETWORK_FAILURE":        true,
	"UNREGISTERED_FAILURE":   true,
	"IDENTITY_FAILURE":       true,
	"RATE_LIMIT_FAILURE":     true,
	"PROOF_REQUIRED_FAILURE": true,
}

func (c *Client) Send(ctx context.Context, msg entity.SignalMessage) (entity.SignalSent, error) {
	if err := entity.ValidateSignalMessage(msg); err != nil {
		return entity.SignalSent{}, err
	}
	params := map[string]any{"message": msg.Message}
	target := msg.GroupID
	if msg.GroupID != "" {
		params["groupId"] = msg.GroupID
	} else {
		params["recipient"] = []string{msg.Recipient}
		target = msg.Recipient
	}
	if len(msg.Attachments) > 0 {
		// Paths on this host; the daemon reads the files itself.
		params["attachments"] = msg.Attachments
	}
	var result sendResult
	if err := c.call(ctx, "send", c.params(params), &result, true); err != nil {
		return entity.SignalSent{}, err
	}
	return classify(result, target)
}

// classify turns the daemon's answer to a send into a result. Only a
// response whose every recipient reports a known failure is a definite
// failure, which may be retried without risking a duplicate. A response
// without a valid timestamp or recipient results, or whose results are not
// understood, leaves the outcome unknown. Any SUCCESS means the message was
// sent, even when other recipients failed (a partial delivery): sending it
// again would reach those who already got it.
func classify(result sendResult, target string) (entity.SignalSent, error) {
	succeeded, failed := 0, 0
	for _, r := range result.Results {
		switch {
		case r.Type == resultSuccess:
			succeeded++
		case failureTypes[r.Type]:
			failed++
		}
	}
	switch {
	case len(result.Results) > 0 && failed == len(result.Results):
		return entity.SignalSent{}, errors.New("signal-cli reported that no recipient accepted the message")
	case result.Timestamp < minTimestamp || result.Timestamp > maxTimestamp:
		return entity.SignalSent{}, fmt.Errorf("%w (the response has no valid send timestamp)", entity.ErrSignalDeliveryUnknown)
	case len(result.Results) == 0:
		return entity.SignalSent{}, fmt.Errorf("%w (the response has no recipient results)", entity.ErrSignalDeliveryUnknown)
	case succeeded == 0:
		return entity.SignalSent{}, fmt.Errorf("%w (the response has recipient results of an unknown type)", entity.ErrSignalDeliveryUnknown)
	}
	return entity.SignalSent{Timestamp: result.Timestamp, Target: target, Recipients: len(result.Results),
		Failed: len(result.Results) - succeeded}, nil
}

// params adds the configured account to params; without one, account is
// left out so a single-account daemon uses its own.
func (c *Client) params(params map[string]any) map[string]any {
	if params == nil {
		params = make(map[string]any)
	}
	if c.account != "" {
		params["account"] = c.account
	}
	return params
}

func (c *Client) endpoint(path string) string {
	return c.base.String() + path
}

type rpcRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int64          `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code int `json:"code"`
	} `json:"error"`
}

// call runs one JSON-RPC method and decodes its result into result. write
// is true for a send, whose failures after the request left are reported
// as entity.ErrSignalDeliveryUnknown: the daemon may have sent it.
func (c *Client) call(ctx context.Context, method string, params map[string]any, result any, write bool) error {
	if c.err != nil {
		return c.err
	}
	id := c.ids.Add(1)
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("/api/v1/rpc"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return transportError(err, write)
	}
	defer response.Body.Close()
	// unknown reports a failure after the daemon got the request.
	unknown := func(reason string) error {
		if write {
			return fmt.Errorf("%w (%s)", entity.ErrSignalDeliveryUnknown, reason)
		}
		return fmt.Errorf("signal-cli %s: %s", method, reason)
	}
	switch {
	case response.StatusCode >= 300 && response.StatusCode < 500:
		// Redirects and client errors: the daemon did not run the method.
		return fmt.Errorf("signal-cli %s: the daemon answered HTTP %d; check %s", method, response.StatusCode, EnvURL)
	case response.StatusCode != http.StatusOK:
		return unknown(fmt.Sprintf("the daemon answered HTTP %d", response.StatusCode))
	case response.ContentLength > maxResponseBytes:
		return unknown("the response is too large")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		if write {
			return fmt.Errorf("%w (%w)", entity.ErrSignalDeliveryUnknown, transportError(err, false))
		}
		return transportError(err, false)
	}
	if len(data) > maxResponseBytes {
		return unknown("the response is too large")
	}
	var decoded rpcResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		return unknown("the response is not valid JSON-RPC")
	}
	var gotID int64
	if decoded.JSONRPC != "2.0" || json.Unmarshal(decoded.ID, &gotID) != nil || gotID != id {
		return unknown("the response does not match the request")
	}
	if decoded.Error != nil {
		// The daemon refused the request, so nothing was sent. Its message
		// may quote recipients, so only the code is kept.
		return fmt.Errorf("signal-cli rejected %s (JSON-RPC error %d)", method, decoded.Error.Code)
	}
	if len(decoded.Result) == 0 || string(decoded.Result) == "null" {
		return unknown("the response has no result")
	}
	if err := json.Unmarshal(decoded.Result, result); err != nil {
		return unknown("the result is not in the expected form")
	}
	return nil
}

// transportError classifies a failed HTTP exchange. A connection that was
// never made sent nothing, whatever the method; after that, a send's outcome
// is unknown.
func transportError(err error, write bool) error {
	var dns *net.DNSError
	var op *net.OpError
	if errors.As(err, &dns) || (errors.As(err, &op) && op.Op == "dial") {
		return fmt.Errorf("%w: the signal-cli daemon cannot be reached; check that it is running and %s", entity.ErrSignalUnavailable, EnvURL)
	}
	timedOut := errors.Is(err, context.DeadlineExceeded)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		timedOut = true
	}
	switch {
	case write && timedOut:
		return fmt.Errorf("%w (%w)", entity.ErrSignalDeliveryUnknown, context.DeadlineExceeded)
	case write && errors.Is(err, context.Canceled):
		return fmt.Errorf("%w (%w)", entity.ErrSignalDeliveryUnknown, context.Canceled)
	case write:
		return fmt.Errorf("%w (the connection to the daemon failed)", entity.ErrSignalDeliveryUnknown)
	case timedOut:
		return fmt.Errorf("the signal-cli daemon did not answer in time: %w", context.DeadlineExceeded)
	case errors.Is(err, context.Canceled):
		return context.Canceled
	default:
		return fmt.Errorf("%w: the connection to the signal-cli daemon failed", entity.ErrSignalUnavailable)
	}
}
