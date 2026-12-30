package tui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
)

const (
	healthConcurrency = 3
	healthTimeout     = 15 * time.Second
)

// Only the readings and the worker limit survive closing the panel. In
// particular, a new visit never selects or rechecks a previous target.
type healthSession struct {
	panel *healthPanel
	saved map[[32]byte]healthReading
	slots chan struct{}
}

type healthPanel struct {
	rows, visible, queue      []*healthRow
	filter                    string
	cursor, selected, running int
	owner                     context.Context
	cancel                    context.CancelFunc
}

type healthRow struct {
	name, label string
	id          [32]byte
	marked      bool
	healthReading
}

type healthReading struct {
	engine, state string
	elapsed       time.Duration
	lastOK        time.Time
}

type healthResult struct {
	owner   context.Context
	row     *healthRow
	reading healthReading
}

// Bind a reading to the complete saved definition, including the route
// and client. No environment, keyring or provider lookup is needed.
func healthID(c config.Connection, client string) [32]byte {
	data, _ := json.Marshal(c)
	return sha256.Sum256(append(data, client...))
}

func healthName(name string) bool {
	return sessionName(name) && !strings.ContainsAny(name, ":\\") &&
		!strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "~/") &&
		!strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../")
}

func (m *Model) showHealth() {
	m.stopHealth()
	p := &healthPanel{}
	if m.health.slots == nil {
		m.health.slots = make(chan struct{}, healthConcurrency)
	}
	selected := m.browsedProfile()
	// Resolve qualified aliases to their canonical row once. Valid client
	// definitions guarantee unique selectors and ownership of the target.
	clients := map[string]string{}
	aliases := map[string][]string{}
	if m.cfg.ValidateClients() == nil {
		for _, client := range m.cfg.Clients {
			for _, name := range client.Profiles {
				clients[name] = client.Name
			}
			for alias, name := range client.Aliases {
				if key := client.Name + "/" + alias; healthName(key) {
					aliases[name] = append(aliases[name], key)
				}
			}
		}
	}
	counts := map[string]int{}
	for _, c := range m.cfg.Connections {
		counts[c.Name]++
	}
	saved := make(map[[32]byte]healthReading)
	for _, c := range m.cfg.Connections {
		r := &healthRow{label: "Invalid profile"}
		r.state = "invalid"
		if healthName(c.Name) {
			r.label = render.Cell(c.Name)
			client := clients[c.Name]
			if client != "" && healthName(client) {
				r.label += " · " + render.Cell(client)
			}
			if keys := aliases[c.Name]; len(keys) > 0 {
				slices.Sort(keys)
				r.label += " · " + render.Cell(strings.Join(keys, ", "))
			}
			if counts[c.Name] == 1 && c.Validate() == nil && !m.cfg.IsClientAlias(c.Name) {
				r.name, r.id = c.Name, healthID(c, client)
				r.state = "unchecked"
				if c.Env == "" && c.Keyring == "" && c.SecretRef == "" {
					r.engine = c.Engine().Name
				}
				if prev, ok := m.health.saved[r.id]; ok {
					r.healthReading = prev
					saved[r.id] = prev
				}
			}
		}
		if c.Production {
			r.label = "PROD " + r.label
		}
		if selected == c.Name {
			p.cursor = len(p.rows)
		}
		p.rows = append(p.rows, r)
	}
	p.visible = p.rows
	m.health.panel, m.health.saved = p, saved
}

func (m *Model) healthKey(k tea.KeyPressMsg) tea.Cmd {
	p := m.health.panel
	switch k.String() {
	case "esc":
		m.stopHealth()
		m.health.panel = nil
	case "ctrl+c":
		m.stopHealth()
		return m.requestQuit()
	case "ctrl+x":
		m.stopHealth()
	case "ctrl+r":
		m.showHealth()
	case "up":
		p.cursor--
	case "down":
		p.cursor++
	case "pgup":
		p.cursor -= m.healthRows()
	case "pgdown":
		p.cursor += m.healthRows()
	case "home":
		p.cursor = 0
	case "end":
		p.cursor = len(p.visible) - 1
	case "space":
		if p.cancel == nil && len(p.visible) > 0 {
			if r := p.visible[p.cursor]; r.name != "" {
				r.marked = !r.marked
				if r.marked {
					p.selected++
				} else {
					p.selected--
				}
			}
		}
	case "enter":
		if p.cancel != nil || p.selected == 0 {
			return nil
		}
		p.owner, p.cancel = context.WithCancel(m.session)
		for _, r := range p.rows {
			if r.marked {
				r.state, r.elapsed = "queued", 0
				p.queue = append(p.queue, r)
			}
		}
		return m.nextHealth()
	default:
		switch k.String() {
		case "ctrl+u":
			p.filter = ""
		case "backspace":
			runes := []rune(p.filter)
			p.filter = string(runes[:max(0, len(runes)-1)])
		default:
			if k.Text == "" || !healthName(p.filter+k.Text) {
				return nil
			}
			p.filter += k.Text
		}
		p.cursor, p.visible = 0, nil
		for _, r := range p.rows {
			if strings.Contains(strings.ToLower(r.label), strings.ToLower(p.filter)) {
				p.visible = append(p.visible, r)
			}
		}
	}
	p.cursor = max(0, min(p.cursor, len(p.visible)-1))
	return nil
}

func (m *Model) stopHealth() {
	p := m.health.panel
	if p == nil || p.cancel == nil {
		return
	}
	p.cancel()
	p.owner, p.cancel, p.running, p.queue = nil, nil, 0, nil
	for _, r := range p.rows {
		if r.state == "checking" || r.state == "queued" {
			r.state = "cancelled"
			m.health.saved[r.id] = r.healthReading
		}
	}
}

func (m Model) healthProfile(r *healthRow) (config.Connection, bool) {
	c, ok := m.savedProfile(r.name)
	return c, ok && !m.cfg.IsClientAlias(r.name) && healthID(c, m.cfg.ClientForProfile(r.name)) == r.id
}

func (m *Model) nextHealth() tea.Cmd {
	p := m.health.panel
	var cmds []tea.Cmd
	for p.running < healthConcurrency && len(p.queue) > 0 {
		r := p.queue[0]
		p.queue = p.queue[1:]
		c, ok := m.healthProfile(r)
		if !ok {
			r.healthReading = healthReading{state: "changed"}
			continue
		}
		if c.SSH != nil {
			c.SSH = new(*c.SSH)
		}
		r.state = "checking"
		p.running++
		owner, open, slots := p.owner, m.open, m.health.slots
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(owner, healthTimeout)
			defer cancel()
			return healthResult{owner, r, checkHealth(ctx, c, open, slots)}
		})
	}
	if p.running == 0 {
		m.stopHealth()
	}
	return tea.Batch(cmds...)
}

func (m *Model) finishHealth(msg healthResult) tea.Cmd {
	p := m.health.panel
	if p == nil || p.owner != msg.owner || msg.owner.Err() != nil || msg.row.state != "checking" {
		return nil
	}
	p.running--
	r := msg.row
	if _, ok := m.healthProfile(r); !ok {
		r.healthReading = healthReading{state: "changed"}
	} else {
		if msg.reading.lastOK.IsZero() {
			msg.reading.lastOK = r.lastOK
		}
		r.healthReading = msg.reading
		m.health.saved[r.id] = r.healthReading
	}
	return m.nextHealth()
}

// Some keyrings and drivers cannot interrupt a call. Time out the UI but
// hold the slot across retries until the worker has closed any late pool.
func checkHealth(ctx context.Context, c config.Connection, open openBackend, slots chan struct{}) healthReading {
	start := time.Now()
	out := make(chan healthReading, 1)
	select {
	case <-ctx.Done():
	case slots <- struct{}{}:
		go func() {
			defer func() { <-slots }()
			out <- pingProfile(ctx, c, open)
		}()
	}
	var reading healthReading
	select {
	case <-ctx.Done():
	case reading = <-out:
	}
	if ctx.Err() != nil {
		reading = healthReading{state: "timeout"}
		if errors.Is(ctx.Err(), context.Canceled) {
			reading.state = "cancelled"
		}
	}
	reading.elapsed = time.Since(start)
	return reading
}

func pingProfile(ctx context.Context, c config.Connection, open openBackend) healthReading {
	var reading healthReading
	if c.Env == "" && c.Keyring == "" && c.SecretRef == "" {
		reading.engine = c.Engine().Name
	}
	dsn, err := c.ResolveDSNContext(ctx)
	if err == nil && strings.TrimSpace(dsn) != "" && ctx.Err() == nil {
		if scheme, _, ok := strings.Cut(dsn, ":"); ok && scheme != "" {
			if strings.EqualFold(scheme, "postgresql") {
				scheme = "postgres"
			}
			reading.engine = engineName(strings.ToLower(scheme))
		}
		// Like CLI ping, open read-only and use the driver's own probe.
		pool, openErr := open(ctx, dsn, true, c.SSH)
		if pool != nil {
			defer pool.Close()
			if openErr == nil {
				reading.engine = engineName(pool.Driver())
				reading.state, reading.lastOK = "ok", time.Now()
				return reading
			}
		}
		err = openErr
	}
	reading.state = "failed"
	if errors.Is(err, context.DeadlineExceeded) {
		reading.state = "timeout"
	} else if errors.Is(err, context.Canceled) {
		reading.state = "cancelled"
	}
	return reading
}
