//go:build !linux

package mountguard

import (
	"errors"
	"os"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func load(_ *state.Store, extra rules) (rules, error) {
	if len(extra) != 0 {
		return nil, errors.New("OSS_TRANSFER_REQUIRED_MOUNTS requires Linux")
	}
	return nil, nil
}
func verify(*os.Root, string, rules) error { return nil }
