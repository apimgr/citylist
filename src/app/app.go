package app

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/server"
)

// Run starts Citylist using the resolved process configuration.
func Run(ctx context.Context, cfg config.ServerConfig) error {
	Version = cfg.BuildVersion
	CommitID = cfg.BuildCommitID
	BuildEpoch = cfg.BuildEpoch
	OfficialSite = cfg.OfficialSite
	if cfg.ProjectName != "" {
		projectName = cfg.ProjectName
	}
	if cfg.InternalName != "" {
		internalName = cfg.InternalName
	}
	Commit = CommitID
	if len(Commit) > 7 {
		Commit = Commit[:7]
	}
	BuildDate = "N/A"
	if epoch, err := strconv.ParseInt(BuildEpoch, 10, 64); err == nil && epoch > 0 {
		BuildDate = time.Unix(epoch, 0).UTC().Format(time.RFC3339)
	}
	return runServer(ctx, cfg)
}

func run(ctx context.Context, srv *server.Server, addr string, listeners []net.Listener, ready chan<- struct{}) error {
	if ready != nil {
		close(ready)
	}
	return srv.RunListeners(ctx, addr, listeners)
}
