// Copyright 2026 The Bucketeer Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/slack-go/slack"
	"go.uber.org/zap"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"google.golang.org/grpc/metadata"

	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/locale"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	subscriptiondomain "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/domain"
	domainproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	subscriptionproto "github.com/bucketeer-io/bucketeer/v2/proto/subscription"
	senderproto "github.com/bucketeer-io/bucketeer/v2/proto/subscription/sender"
)

const (
	linkTemplate = "<%s|%s>"
	// webhookTimeout bounds a single webhook delivery so that an unresponsive
	// endpoint cannot stall the notification pipeline.
	webhookTimeout = 10 * time.Second
)

var (
	ErrUnknownNotification = errors.New("slacknotifier: unknown notification")
	ErrInvalidLanguage     = errors.New("slacknotifier: invalid language")
	// ErrInvalidRecipient marks a failure caused by the recipient itself, such as
	// a deleted or revoked webhook. Retrying will not succeed until the
	// subscription is fixed, so callers may skip it without failing the whole send.
	ErrInvalidRecipient = errors.New("slacknotifier: invalid recipient")
)

type options struct {
	metrics metrics.Registerer
	logger  *zap.Logger
}

var defaultOptions = options{
	logger: zap.NewNop(),
}

type Option func(*options)

func WithMetrics(r metrics.Registerer) Option {
	return func(opts *options) {
		opts.metrics = r
	}
}

func WithLogger(logger *zap.Logger) Option {
	return func(opts *options) {
		opts.logger = logger
	}
}

type slackNotifier struct {
	webURL     string
	httpClient *http.Client
	logger     *zap.Logger
	opts       *options
}

func NewSlackNotifier(webURL string, opts ...Option) Notifier {
	options := defaultOptions
	for _, opt := range opts {
		opt(&options)
	}
	if options.metrics != nil {
		registerMetrics(options.metrics)
	}
	return &slackNotifier{
		webURL:     webURL,
		httpClient: newWebhookHTTPClient(),
		opts:       &options,
		logger:     options.logger.Named("sender"),
	}
}

// newWebhookHTTPClient returns the client used to deliver webhook messages.
// It enforces a request timeout and never follows redirects, so the request
// always ends at the configured Slack endpoint.
func newWebhookHTTPClient() *http.Client {
	return &http.Client{
		Timeout: webhookTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (n *slackNotifier) Notify(
	ctx context.Context,
	notification *senderproto.Notification,
	recipient *subscriptionproto.Recipient,
	language subscriptionproto.Recipient_Language,
) error {
	if recipient.Type != subscriptionproto.Recipient_SlackChannel {
		return nil
	}
	receivedCounter.WithLabelValues(typeSlack).Inc()
	if err := n.notify(ctx, notification, recipient.SlackChannelRecipient, language); err != nil {
		// Invalid recipients are already logged as warnings where they are detected.
		if !errors.Is(err, ErrInvalidRecipient) {
			n.logger.Error("Failed to notify",
				zap.Error(err),
			)
		}
		handledCounter.WithLabelValues(typeSlack, codeFail).Inc()
		return err
	}
	handledCounter.WithLabelValues(typeSlack, codeSuccess).Inc()
	return nil
}

func (n *slackNotifier) notify(
	ctx context.Context,
	notification *senderproto.Notification,
	slackRecipient *subscriptionproto.SlackChannelRecipient,
	language subscriptionproto.Recipient_Language,
) error {
	// Subscriptions created before the URL was validated at creation time may
	// still point elsewhere; never deliver to anything but a Slack incoming webhook.
	if err := subscriptiondomain.ValidateSlackWebhookURL(slackRecipient.WebhookUrl); err != nil {
		n.logger.Warn("Skipped a recipient whose webhook URL is not a Slack incoming webhook",
			zap.Error(err),
			// Avoid logging a webhook URL which contains secret.
			zap.String("slackRecipientId", subscriptiondomain.SlackChannelRecipientID(slackRecipient.WebhookUrl)),
		)
		return fmt.Errorf("%w: %w", ErrInvalidRecipient, err)
	}
	localizer, err := n.newLocalizer(ctx, language)
	if err != nil {
		return err
	}
	msg, err := n.createMessage(notification, slackRecipient, localizer)
	if err != nil {
		return err
	}
	if err = n.postWebhook(ctx, msg, slackRecipient.WebhookUrl); err != nil {
		// FIXME: Retry?
		return err
	}
	return nil
}

func (n *slackNotifier) newLocalizer(
	ctx context.Context,
	language subscriptionproto.Recipient_Language,
) (locale.Localizer, error) {
	var l string
	switch language {
	case subscriptionproto.Recipient_JAPANESE:
		l = locale.Ja
	case subscriptionproto.Recipient_ENGLISH:
		l = locale.En
	default:
		return nil, ErrInvalidLanguage
	}
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{l},
	})
	return locale.NewLocalizer(ctx), nil
}

func (n *slackNotifier) createMessage(
	notification *senderproto.Notification,
	slackRecipient *subscriptionproto.SlackChannelRecipient,
	localizer locale.Localizer,
) (*slack.WebhookMessage, error) {
	attachment, err := n.createAttachment(notification, localizer)
	if err != nil {
		return nil, err
	}
	msg := &slack.WebhookMessage{
		Attachments: []slack.Attachment{*attachment},
	}
	return msg, nil
}

func (n *slackNotifier) createAttachment(
	notification *senderproto.Notification,
	localizer locale.Localizer,
) (*slack.Attachment, error) {
	switch notification.Type {
	case senderproto.Notification_DomainEvent:
		return n.createDomainEventAttachment(notification.DomainEventNotification, localizer)
	case senderproto.Notification_FeatureStale:
		return n.createFeatureStaleAttachment(notification.FeatureStaleNotification, localizer)
	case senderproto.Notification_ExperimentRunning:
		return n.createExperimentRunningAttachment(notification.ExperimentRunningNotification, localizer)
	case senderproto.Notification_MauCount:
		return n.createMAUCountAttachment(notification.MauCountNotification, localizer)
	case senderproto.Notification_DemoOrganizationCreation:
		return n.createDemoOrganizationCreationAttachment(notification.DemoOrganizationCreationNotification)
	}
	return nil, ErrUnknownNotification
}

func (n *slackNotifier) createDemoOrganizationCreationAttachment(
	notification *senderproto.DemoOrganizationCreationNotification,
) (*slack.Attachment, error) {
	url, err := domainevent.URL(
		domainproto.Event_ORGANIZATION,
		n.webURL,
		"",
		notification.OrganizationId,
	)
	if err != nil {
		n.logger.Error("Failed to create URL for demo organization",
			zap.Error(err),
			zap.String("organizationId", notification.OrganizationId),
		)
		return nil, err
	}

	attachment := &slack.Attachment{
		Color:      "#36a64f",
		AuthorName: notification.OwnerEmail,
		Text: "A new demo organization has been created.\n\n" +
			"Organization ID: " + notification.OrganizationId + "\n" +
			"Organization Name: " + notification.OrganizationName + "\n" +
			"Owner Email: " + notification.OwnerEmail + "\n" +
			"URL: " + fmt.Sprintf(linkTemplate, url, notification.OrganizationName),
	}

	return attachment, nil
}

func (n *slackNotifier) createDomainEventAttachment(
	notification *senderproto.DomainEventNotification,
	localizer locale.Localizer,
) (*slack.Attachment, error) {
	// handle loc if multi-lang is necessary
	localizedMessage := domainevent.LocalizedMessage(notification.Type, localizer)

	id := notification.EntityId

	// For AutoOpsRule and ProgressiveRollout, the id in the url is the feature_id
	if notification.EntityType == domainproto.Event_AUTOOPS_RULE ||
		notification.EntityType == domainproto.Event_PROGRESSIVE_ROLLOUT {
		var entityData map[string]any
		if err := json.Unmarshal([]byte(notification.EntityData), &entityData); err == nil {
			if featureID, ok := entityData["feature_id"].(string); ok && featureID != "" {
				id = featureID
			}
		}
	}

	url, err := domainevent.URL(
		notification.EntityType,
		n.webURL,
		notification.EnvironmentUrlCode,
		id,
	)
	if err != nil {
		return nil, err
	}
	attachment := &slack.Attachment{
		Color:      "#36a64f",
		AuthorName: notification.Editor.Email,
		Text: localizedMessage.Message + "\n\n" +
			"Environment: " + notification.EnvironmentName + "\n" +
			"Entity ID: " + notification.EntityId + "\n" +
			"URL: " + url,
	}
	if notification.EntityType == domainproto.Event_FEATURE {
		if summary := featureChangeSummary(notification, localizer); summary != "" {
			attachment.Text += "\n\n" + summary
		}
	}
	return attachment, nil
}

func (n *slackNotifier) createFeatureStaleAttachment(
	notification *senderproto.FeatureStaleNotification,
	localizer locale.Localizer,
) (*slack.Attachment, error) {
	featureListMsg := ""
	for _, feature := range notification.Features {
		url, err := domainevent.URL(
			domainproto.Event_FEATURE,
			n.webURL,
			notification.EnvironmentUrlCode,
			feature.Id,
		)
		if err != nil {
			return nil, err
		}
		newLine := "- ID: `" + feature.Id + "`, Name: *" + fmt.Sprintf(linkTemplate, url, feature.Name) + "*\n"
		featureListMsg = featureListMsg + newLine
	}
	msg := localizer.MustLocalizeWithTemplate(
		locale.NotificationFeatureStaleTemplate,
		strconv.Itoa(featuredomain.SecondsToStale/24/60/60),
	)
	attachment := &slack.Attachment{
		Color:      "#F4D03F",
		MarkdownIn: []string{"text"},
		Text: msg + "\n\n" +
			"Environment: " + notification.EnvironmentName + "\n\n" +
			"Feature flags: \n\n" +
			featureListMsg,
	}
	return attachment, nil
}

func (n *slackNotifier) createExperimentRunningAttachment(
	notification *senderproto.ExperimentRunningNotification,
	localizer locale.Localizer,
) (*slack.Attachment, error) {
	listMsg := ""
	now := time.Now()
	for _, e := range notification.Experiments {
		url, err := domainevent.URL(
			domainproto.Event_EXPERIMENT,
			n.webURL,
			notification.EnvironmentUrlCode,
			e.Id,
		)
		if err != nil {
			return nil, err
		}
		nameLink := fmt.Sprintf(linkTemplate, url, e.Name)
		daysLeft := localizer.MustLocalizeWithTemplate(
			locale.NotificationExperimentDaysLeftTemplate,
			fmt.Sprintf("`%d`", lastDays(now, time.Unix(e.StopAt, 0))),
		)
		newLine := fmt.Sprintf("- %s, Name: *%s*\n", daysLeft, nameLink)
		listMsg = listMsg + newLine
	}
	msg := localizer.MustLocalize(locale.NotificationExperimentRunning)
	attachment := &slack.Attachment{
		Color:      "#3498DB",
		MarkdownIn: []string{"text"},
		Text: msg + "\n\n" +
			"Environment: " + notification.EnvironmentName + "\n\n" +
			"Experiments: \n\n" +
			listMsg,
	}
	return attachment, nil
}

func (n *slackNotifier) createMAUCountAttachment(
	notification *senderproto.MauCountNotification,
	localizer locale.Localizer,
) (*slack.Attachment, error) {
	msg := localizer.MustLocalizeWithTemplate(
		locale.NotificationMAUCountTemplate,
		strconv.Itoa(int(notification.Month)),
	)
	p := message.NewPrinter(language.English)
	attachment := &slack.Attachment{
		Color:      "#3498DB",
		MarkdownIn: []string{"text"},
		Text: msg + "\n\n" +
			"Environment: " + notification.EnvironmentName + "\n" +
			p.Sprintf("Event count: %d", notification.EventCount) + "\n" +
			p.Sprintf("User count: %d", notification.UserCount),
	}
	return attachment, nil
}

func lastDays(now, stopAt time.Time) int {
	return int(stopAt.Sub(now).Hours() / 24)
}

func (n *slackNotifier) postWebhook(ctx context.Context, msg *slack.WebhookMessage, webhookURL string) error {
	if err := slack.PostWebhookCustomHTTPContext(ctx, webhookURL, n.httpClient, msg); err != nil {
		// Classify before masking, since masking may drop the original error type.
		permanent := isPermanentRecipientError(err)
		// Transport errors embed the request URL, which contains the secret,
		// so mask it before the error is logged here or returned to callers
		// that log it themselves.
		err = maskWebhookURLInError(err, webhookURL)
		if permanent {
			n.logger.Warn("Failed to post a message because the webhook is no longer valid",
				zap.Error(err),
				// Avoid logging a webhook URL which contains secret.
				zap.String("slackRecipientId", subscriptiondomain.SlackChannelRecipientID(webhookURL)),
			)
			return fmt.Errorf("%w: %w", ErrInvalidRecipient, err)
		}
		n.logger.Error("Failed to post a message",
			zap.Error(err),
			// Avoid logging a webhook URL which contains secret.
			zap.String("slackRecipientId", subscriptiondomain.SlackChannelRecipientID(webhookURL)),
		)
		return err
	}
	return nil
}

// isPermanentRecipientError reports whether Slack rejected the webhook itself:
// 403 for a revoked webhook, 404 for a deleted one and 410 for an archived channel.
// Other statuses such as 400 (bad payload), 408 or 429 do not mean the
// recipient is broken, so they are left to be reported as delivery errors.
func isPermanentRecipientError(err error) bool {
	var statusErr slack.StatusCodeError
	if !errors.As(err, &statusErr) {
		return false
	}
	switch statusErr.HTTPStatusCode() {
	case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	default:
		return false
	}
}

// maskWebhookURLInError replaces the webhook URL embedded in err (for example
// by *url.Error on transport failures) with its masked form. Errors that do
// not mention the URL are returned unchanged so that their type is preserved.
func maskWebhookURLInError(err error, webhookURL string) error {
	secrets := []string{webhookURL}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		secrets = append(secrets, urlErr.URL)
	}
	msg := err.Error()
	masked := msg
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		replacement := subscriptiondomain.MaskWebhookURL(secret)
		// url.Error formats the URL with %q, which escapes characters such
		// as quotes, so the quoted form has to be replaced as well as the
		// raw one.
		masked = strings.ReplaceAll(masked, strconv.Quote(secret), strconv.Quote(replacement))
		masked = strings.ReplaceAll(masked, secret, replacement)
	}
	if masked == msg {
		return err
	}
	return errors.New(masked)
}
