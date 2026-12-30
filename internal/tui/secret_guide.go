package tui

import (
	"context"
	"errors"
	"os"
	"reflect"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/secretref"
)

// Only fixed outcomes cross the command boundary. Neither an exit code
// nor the text of a provider failure identifies a locked or missing item.
type secretProblem string

const (
	secretProviderMissing secretProblem = "Missing provider"
	secretUnavailable     secretProblem = "Reference unavailable"
	secretRejected        secretProblem = "Connection rejected"
	secretUnknown         secretProblem = "Inconclusive failure"
	secretLookupTimeout   secretProblem = "Lookup timed out"
	secretConnectTimeout  secretProblem = "Connection timed out"
	secretTargetChanged   secretProblem = "Saved target changed"
	secretCancelled       secretProblem = "Attempt cancelled"
)

func (p secretProblem) Error() string { return string(p) }

func secretLookupProblem(err error) secretProblem {
	switch {
	case errors.Is(err, context.Canceled):
		return secretCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return secretLookupTimeout
	case errors.Is(err, secretref.ErrProviderMissing):
		return secretProviderMissing
	case secretref.Unavailable(err):
		return secretUnavailable
	default:
		return secretUnknown
	}
}

func secretConnectionProblem(err error) secretProblem {
	if problem, ok := err.(secretProblem); ok {
		return problem
	}
	switch errcode.Classify(err, errcode.ConnectionFailed) {
	case errcode.Timeout:
		return secretConnectTimeout
	case errcode.Cancelled:
		return secretCancelled
	case errcode.PermissionDenied:
		// A local file permission error is not a database rejection.
		if !errors.Is(err, os.ErrPermission) {
			return secretRejected
		}
	}
	return secretUnknown
}

func (p secretProblem) advice() string {
	switch p {
	case secretProviderMissing:
		return "Install the provider CLI. Check PATH for lazydb."
	case secretUnavailable:
		return "Check provider sign-in, read access and the URL or mapped fields privately."
	case secretRejected:
		return "Access was denied. Verify the database login and permissions privately."
	case secretLookupTimeout:
		return "Check provider availability and your sign-in session."
	case secretConnectTimeout:
		return "Check the network, SSH route, TLS and database availability."
	case secretUnknown:
		return "Check the profile, provider access, network, SSH route and TLS."
	case secretTargetChanged:
		return "Saved drafts were not restored. Verify the target before connecting."
	case secretCancelled:
		return "Retry only when ready."
	default:
		return "Verify the target after a credential change."
	}
}

func secretProgram(c config.Connection) string {
	if c.SecretRef != "" {
		return c.SecretRef.Executable()
	}
	return "op"
}

func (m *Model) showSecretGuide() {
	if m.secretProfile == nil || m.cancelConnect != nil {
		return
	}
	name := "Selected profile"
	if config.ValidPublicName(m.profileName) {
		name = render.Cell(m.profileName)
	}
	title := m.secretProblem.Error()
	if title == "" {
		title = "Reconnect profile"
	}
	m.dialog = &dialog{
		mode: secretGuideDialog, title: title, reference: m.secretProfile,
		lines: []string{
			name + " · " + secretProgram(*m.secretProfile),
			m.secretProblem.advice(), "",
			"F12 reads the reference again and reconnects this tab. Drafts stay. Results clear. No SQL is replayed.",
			"Renamed reference? Update the saved profile privately. Ctrl+R reviews it offline.",
		},
	}
}

// Read the exact saved name, never the active index or an alias. Permit
// only a reference change within the same provider, route, client, guard
// and mask policy. Do not import other config edits into a running session.
func (m Model) reloadReference() (*config.Connection, int) {
	cfg, err := config.Load()
	if err != nil || cfg.ValidateClients() != nil || m.pinned(m.workspace) || cfg.ClientForProfile(m.profileName) != m.clientName {
		return nil, -1
	}
	i, err := cfg.Find(m.profileName)
	if err != nil {
		return nil, -1
	}
	next := cfg.Connections[i]
	index, err := m.cfg.Find(m.profileName)
	if err != nil || !next.HasSecretRef() || next.Validate() != nil || secretProgram(next) != secretProgram(*m.secretProfile) ||
		next.OPFields.Driver != m.secretProfile.OPFields.Driver {
		return nil, -1
	}
	// Port 0 in an in-memory profile and the decoded default 22
	// represent the same SSH endpoint.
	if (next.SSH == nil) != (m.ssh == nil) || next.SSH != nil && (next.SSH.User != m.ssh.User ||
		next.SSH.Address() != m.ssh.Address() || next.SSH.KnownHosts != m.ssh.KnownHosts) {
		return nil, -1
	}
	next.SSH = m.ssh
	current := m.cfg.Connections[index]
	if !current.HasSecretRef() {
		return nil, -1
	}
	current.SecretRef, current.OPFields = next.SecretRef, next.OPFields
	if !reflect.DeepEqual(current, next) {
		return nil, -1
	}
	return &current, index
}

func (m *Model) secretGuideKey(key string) tea.Cmd {
	d := m.dialog
	switch key {
	case "ctrl+r":
		next, _ := m.reloadReference()
		d.reference, d.offset = next, 0
		d.lines = d.lines[:1]
		if next == nil {
			d.title = "Cannot reload"
			d.lines = append(d.lines, "Check the saved profile, provider and client. Restart after changes to routing or access settings.")
			return nil
		}
		d.title = "Reference changed"
		if next.SecretRef == m.secretProfile.SecretRef && next.OPFields == m.secretProfile.OPFields {
			d.title = "Reference unchanged"
		}
		d.lines = append(d.lines, "Verify the saved reference privately before retrying.", "F12 uses the reviewed profile and clears results. Drafts stay. No SQL is replayed.")
	case "f12":
		if d.reference == nil || m.cancelConnect != nil {
			return nil
		}
		if m.hasRunningSQL() {
			m.notify("SQL running", "Finish or cancel running queries before reconnecting.")
			return nil
		}
		if d.reference != m.secretProfile {
			// Never follow a second edit that arrived after the review.
			next, i := m.reloadReference()
			if next == nil || !reflect.DeepEqual(d.reference, next) {
				d.title, d.reference, d.offset = "Review expired", nil, 0
				d.lines = append(d.lines[:1], "Profile changed. Press Ctrl+R to review again.")
				return nil
			}
			m.cfg.Connections[i] = *next
			m.secretProfile = next
			m.production = m.production || next.Production
		}
		m.dialog = nil
		return m.reconnect()
	default:
		m.scrollDialog(d, key)
	}
	return nil
}
