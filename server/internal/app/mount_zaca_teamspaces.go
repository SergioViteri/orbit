// Zacatrus patch (ZACA-GO.md): the routes of private teamspaces, in their own mount so upstream's stays as is.

package app

import "github.com/coollabsio/orbit/server/internal/teamspaces"

func init() {
	register(func(m *Mount) error {
		teamspaces.RegisterZaca(m.Router, m.Auth, teamspaces.NewStore(m.DB))
		return nil
	})
}
