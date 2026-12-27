//go:build !linux && !darwin

package update

import (
	"context"
	"errors"
)

type installation struct{}

func installedBinary() *installation { return nil }

func (*installation) replace(context.Context, []byte) error {
	return errors.New("automatic replacement is unavailable. Please " + manual)
}
