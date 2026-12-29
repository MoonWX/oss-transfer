//go:build !linux

package mountguard

import (
	"errors"
	"os"

	"github.com/MoonWX/oss-transfer/internal/state"
)

type policy struct{ rules }

func load(_ *state.Store, extra rules) (*policy, error) {
	if len(extra) != 0 {
		return nil, errors.New("OSS_TRANSFER_REQUIRED_MOUNTS requires Linux")
	}
	return nil, nil
}
func (*policy) verify(*os.Root, string) error { return nil }
