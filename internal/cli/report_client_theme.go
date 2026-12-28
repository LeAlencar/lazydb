package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// A selected theme replaces the entire identity, including logo and formats.
// Never layer a second client's defaults onto a preset or explicit theme.
func (o options) profileTheme(cfg *config.Config, profile string) (*export.ReportTheme, error) {
	if o.reportTheme != nil || o.htmlPath == "" && !slices.Contains(o.outputFormats, "html") {
		return o.reportTheme, nil
	}
	path, err := reporttemplate.ProfileThemePath(cfg, profile)
	if err != nil || path == "" {
		return nil, err
	}
	return export.LoadReportTheme(path)
}

func loadClientTheme(theme config.ClientReportTheme) (*export.ReportTheme, error) {
	path, err := reporttemplate.ClientThemePath(theme)
	if err != nil {
		return nil, err
	}
	return export.LoadReportTheme(path)
}

// Only an explicit render --client reads configuration. The preview uses
// supplied rows and never selects a profile or resolves its credentials.
func (o *options) previewClientTheme() error {
	cfg, err := config.Load()
	if err != nil || cfg.ValidateClients() != nil {
		return errors.New("cannot load client settings, see lazydb config check")
	}
	for _, client := range cfg.Clients {
		if client.Name == o.client {
			if o.reportTheme == nil && client.ReportTheme != "" {
				o.reportTheme, err = loadClientTheme(client.ReportTheme)
			}
			return err
		}
	}
	return errors.New("unknown client, see lazydb clients")
}

func checkClientThemes(cfg *config.Config) error {
	for i, client := range cfg.Clients {
		if client.ReportTheme != "" {
			if _, err := loadClientTheme(client.ReportTheme); err != nil {
				return fmt.Errorf("clients[%d].report_theme: %w", i, err)
			}
		}
	}
	return nil
}
