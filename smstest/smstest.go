// Package smstest replaces an application's SMS sender with a [Fake] that
// records sent and queued text messages instead of delivering them to a
// provider.
//
// Install a fake on a test client with [New] and assert on the messages your
// code sent or queued:
//
//	func TestShippingTextsTheCustomer(t *testing.T) {
//		client := laraveltest.New(t, bootstrap.Options())
//		texts := smstest.New(client)
//
//		client.Post("/orders/1/ship", nil).AssertRedirect("/orders/1")
//
//		texts.AssertSent(func(message sms.Message) bool {
//			return message.To == "+15555550123" && strings.Contains(message.Text, "has shipped")
//		})
//	}
//
// The fake validates each message before recording it, so an invalid phone
// number or an empty text still fails the send as it would in production.
package smstest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/internal/fake"
	"go.laravel.com/sms"
)

// Fake is an SMS sender that records each sent or queued text message instead
// of delivering it. Assertions report failures on the test associated with the
// client passed to [New]. Fake is safe for concurrent use.
type Fake struct {
	t testing.TB

	sent   fake.List[sms.Message]
	queued fake.List[sms.QueuedMessage]
}

// New installs a [Fake] on the application that client tests and returns it.
// Assertions on the returned fake report failures to the client's test. New
// fails the test if an SMS fake is already installed, and panics if
// client.Context does not carry a test client.
func New(client interface{ Context() context.Context }) *Fake {
	f := &Fake{}
	f.t = fake.Install(client, "smstest.New", "keep the fake that call returned, and assert on it", func(app interface{ SMS() *sms.Texter }) bool {
		return app.SMS().Fake(f)
	})

	return f
}

// Send records a sent text message. It always returns a nil error.
func (f *Fake) Send(_ context.Context, message sms.Message) error {
	f.sent.Add(message)

	return nil
}

// RecordQueued records a text message that [sms.Texter.Queue] would have
// queued. Inside a database transaction, the texter calls RecordQueued only
// after the transaction commits. It always returns a nil error.
func (f *Fake) RecordQueued(_ context.Context, message sms.QueuedMessage) error {
	f.queued.Add(message)

	return nil
}

// Sent returns a copy of every text message recorded by [Fake.Send], in the
// order they were sent.
func (f *Fake) Sent() []sms.Message {
	return f.sent.All()
}

// Queued returns a copy of every queued text message recorded by
// [Fake.RecordQueued], including its queue metadata, in the order they were
// queued.
func (f *Fake) Queued() []sms.QueuedMessage {
	return f.queued.All()
}

// AssertSent fails the test unless at least one sent text message satisfies
// match.
func (f *Fake) AssertSent(match func(message sms.Message) bool) {
	f.t.Helper()
	if !slices.ContainsFunc(f.Sent(), match) {
		f.t.Errorf("smstest: expected a matching text message to be sent, but none was. Recorded:\n%s", f.describe())
	}
}

// AssertSentTimes fails the test unless the number of sent text messages
// equals count.
func (f *Fake) AssertSentTimes(count int) {
	f.t.Helper()
	if sent := len(f.Sent()); sent != count {
		f.t.Errorf("smstest: expected %d text messages to be sent, but %d were. Recorded:\n%s", count, sent, f.describe())
	}
}

// AssertQueued fails the test unless at least one queued text message
// satisfies match. The match function receives the message along with its
// queue metadata:
//
//	texts.AssertQueued(func(message sms.QueuedMessage) bool {
//		return message.Queue == "sms" && message.Delay == 5*time.Minute
//	})
func (f *Fake) AssertQueued(match func(message sms.QueuedMessage) bool) {
	f.t.Helper()
	if !slices.ContainsFunc(f.Queued(), match) {
		f.t.Errorf("smstest: expected a matching text message to be queued, but none was. Recorded:\n%s", f.describe())
	}
}

// AssertQueuedTimes fails the test unless the number of queued text messages
// equals count.
func (f *Fake) AssertQueuedTimes(count int) {
	f.t.Helper()
	if queued := len(f.Queued()); queued != count {
		f.t.Errorf("smstest: expected %d text messages to be queued, but %d were. Recorded:\n%s", count, queued, f.describe())
	}
}

// AssertNothingSent fails the test if any text message was sent or queued.
func (f *Fake) AssertNothingSent() {
	f.t.Helper()
	if len(f.Sent())+len(f.Queued()) > 0 {
		f.t.Errorf("smstest: expected no text message, but some were recorded:\n%s", f.describe())
	}
}

func (f *Fake) describe() string {
	var lines []string
	for _, message := range f.Sent() {
		lines = append(lines, fmt.Sprintf("  sent to %s: %q", message.To, message.Text))
	}
	for _, message := range f.Queued() {
		lines = append(lines, fmt.Sprintf("  queued via %s to %s: %q", message.Sender, message.To, message.Text))
	}
	if len(lines) == 0 {
		return "  (nothing)"
	}

	return strings.Join(lines, "\n")
}
