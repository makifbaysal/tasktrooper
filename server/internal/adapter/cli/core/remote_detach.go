package core

import (
	"errors"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// ReleaseUnlessDetached revokes a remote run's MCP credential unless the run
// was left going on the member's computer (domain.ErrRunDetached): it still
// calls back with that credential, and a later dispatch attaches to it rather
// than starting another. The credential's own TTL ends it then.
func ReleaseUnlessDetached(release func(), err *error) {
	if err != nil && errors.Is(*err, domain.ErrRunDetached) {
		return
	}
	release()
}
