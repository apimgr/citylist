package main

import (
	"context"
	"log"
	"os"

	"github.com/apimgr/citylist/src/app"
	"github.com/apimgr/citylist/src/config"
)

func main() {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	cfg.ProjectName = ProjectName
	cfg.InternalName = internalName
	cfg.BuildVersion = Version
	cfg.BuildCommitID = CommitID
	cfg.BuildEpoch = BuildEpoch
	cfg.OfficialSite = OfficialSite
	if err := app.Run(context.Background(), cfg); err != nil {
		log.Fatal(err)
	}
}
