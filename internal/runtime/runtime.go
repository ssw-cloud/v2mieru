package runtime

import (
	"context"

	"github.com/ssw-cloud/v2mieru/internal/conf"
	panel "github.com/ssw-cloud/v2mieru/internal/panel"
)

type Server interface {
	Start(ctx context.Context) error
	Close() error
	SetAliveList(alive map[int]int)
	UpdateUsers(added, deleted, modified, full []panel.UserInfo) error
	GetUserTrafficSlice(ctx context.Context, reportMin int) ([]panel.UserTraffic, error)
	ConfirmUserTraffic(reported []panel.UserTraffic)
	GetOnlineDevice() []panel.OnlineUser
}

func New(node *panel.NodeInfo, users []panel.UserInfo, alive map[int]int, cfg conf.RuntimeConfig) Server {
	return NewMita(node, users, alive, cfg)
}
