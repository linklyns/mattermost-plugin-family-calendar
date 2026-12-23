package main

import (
	"github.com/mattermost/mattermost/server/public/plugin"
)

func main() {
	pl := &Plugin{}
	plugin.ClientMain(pl)
}
