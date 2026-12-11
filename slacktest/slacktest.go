// Package slacktest replaces an application's Slack client with a [Fake] that
// records posted messages and action responses instead of calling Slack.
//
// Install a fake on a test client with [New] and assert on what was posted:
//
//	func TestDeployingNotifiesTheTeam(t *testing.T) {
//		client := laraveltest.New(t, bootstrap.Options())
//		posts := slacktest.New(client)
//
//		client.Post("/teams/1/deployments", nil).AssertOK()
//
//		posts.AssertSent(func(post slack.Post) bool {
//			return post.Route.Channel == "C0123ABCDEF" && strings.Contains(string(post.Message.Text), "was deployed")
//		})
//	}
//
// The fake validates each message against Slack's limits before recording it,
// so a message Slack would reject still fails the test as it would in
// production.
package slacktest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/internal/fake"
	"go.laravel.com/slack"
)

// Fake records Slack messages and action responses instead of posting them to
// a workspace. Assertions report failures on the test associated with the
// client passed to [New]. Fake is safe for concurrent use.
type Fake struct {
	t testing.TB

	posts fake.List[slack.Post]
}

// New installs a [Fake] on the application that client tests and returns it.
// Assertions on the returned fake report failures to the client's test. New
// fails the test if a Slack fake is already installed, and panics if
// client.Context does not carry a test client.
func New(client interface{ Context() context.Context }) *Fake {
	f := &Fake{}
	f.t = fake.Install(client, "slacktest.New", "keep the fake that call returned, and assert on it", func(app interface{ Slack() *slack.Bot }) bool {
		return app.Slack().Fake(f)
	})

	return f
}

// Record stores a posted Slack message or action response.
func (f *Fake) Record(post slack.Post) {
	f.posts.Add(post)
}

// Sent returns a copy of every recorded message and action response, in the
// order they were posted. Action responses have [slack.Post.Response] set.
func (f *Fake) Sent() []slack.Post {
	return f.posts.All()
}

// AssertSent fails the test unless at least one recorded Slack message or
// action response satisfies match:
//
//	posts.AssertSent(func(post slack.Post) bool {
//		return post.Response == slack.Updated && strings.Contains(string(post.Message.Text), "refunded")
//	})
func (f *Fake) AssertSent(match func(post slack.Post) bool) {
	f.t.Helper()
	if !slices.ContainsFunc(f.Sent(), match) {
		f.t.Errorf("slacktest: expected a matching Slack message to be posted, but none was. Posted:\n%s", describe(f.Sent()))
	}
}

// AssertSentTimes fails the test unless the total number of posted messages
// and action responses equals count.
func (f *Fake) AssertSentTimes(count int) {
	f.t.Helper()
	if sent := len(f.Sent()); sent != count {
		f.t.Errorf("slacktest: expected %d Slack messages to be posted, but %d were. Posted:\n%s", count, sent, describe(f.Sent()))
	}
}

// AssertNothingSent fails the test if any Slack message or action response was
// posted.
func (f *Fake) AssertNothingSent() {
	f.t.Helper()
	if sent := f.Sent(); len(sent) > 0 {
		f.t.Errorf("slacktest: expected no Slack message, but %d were posted:\n%s", len(sent), describe(sent))
	}
}

func describe(posts []slack.Post) string {
	if len(posts) == 0 {
		return "  (nothing)"
	}
	var lines []string
	for _, post := range posts {
		if post.Response != "" {
			lines = append(lines, fmt.Sprintf("  %s in %s: %q", post.Response, post.Route.Channel, post.Message.Text))
			continue
		}
		lines = append(lines, fmt.Sprintf("  to %s: %q", post.Route, post.Message.Text))
	}

	return strings.Join(lines, "\n")
}
