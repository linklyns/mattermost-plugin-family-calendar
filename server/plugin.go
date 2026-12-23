package main

import (
	"context"
	"fmt"
	sq "github.com/Masterminds/squirrel"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"net/http"
	"sync"
)

const (
	BotUsername    = "calendar"
	BotDisplayName = "Calendar"
)

// contextKey keeps this plugin's request context values apart from other packages'.
type contextKey string

const pluginContextKey contextKey = "pluginRequest"

type Plugin struct {
	plugin.MattermostPlugin

	// configurationLock synchronizes access to the configuration.
	configurationLock sync.RWMutex

	// configuration is the active plugin configuration. Consult getConfiguration and
	// setConfiguration for usage.
	configuration *configuration

	router *mux.Router

	DB    *sqlx.DB
	BotId string

	// secret signs button and dialog data. See actionSecret.
	secretLock sync.Mutex
	secret     []byte

	// polls overrides the database poll store in tests.
	polls   pollStore
	signups signupStore
	rsvps   rsvpStore

	// agendaLock stops two taps on the agenda posting two cards.
	agendaLock sync.Mutex

	// cardLock serializes changes to cards.
	cardLock sync.Mutex
}

func (p *Plugin) SetDB(db *sqlx.DB) {
	p.DB = db
}

func (p *Plugin) GetDBPlaceholderFormat() sq.PlaceholderFormat {
	if p.DB == nil {
		return sq.Dollar
	}

	switch p.DB.DriverName() {
	case POSTGRES:
		return sq.Dollar
	case MYSQL:
		return sq.Question
	default:
		return sq.Dollar
	}

}
func (p *Plugin) SetBotId(botId string) {
	p.BotId = botId
}

func (p *Plugin) FromContext(ctx context.Context) *plugin.Context {
	c, _ := ctx.Value(pluginContextKey).(*plugin.Context)
	return c
}

func (p *Plugin) OnActivate() error {

	config := p.API.GetUnsanitizedConfig()

	db := initDb(*config.SqlSettings.DriverName, *config.SqlSettings.DataSource)
	p.SetDB(db)

	migrator := newMigrator(db, p)
	if errMigrate := migrator.migrate(); errMigrate != nil {
		return errMigrate
	}

	if errMigrate := migrator.migrateLegacyRecurrentEvents(); errMigrate != nil {
		return errMigrate
	}

	command, err := p.createCalCommand()
	if err != nil {
		return err
	}

	if err = p.API.RegisterCommand(command); err != nil {
		return err
	}
	if err = p.API.RegisterCommand(createFamilyCommand()); err != nil {
		return err
	}

	botId, errBot := p.API.EnsureBotUser(&model.Bot{
		Username:    BotUsername,
		DisplayName: BotDisplayName,
	})
	if errBot != nil {
		return fmt.Errorf("can't set up the bot account: %w", errBot)
	}

	p.SetBotId(botId)
	p.router = p.InitAPI()

	go NewBackgroundJob(p).Start()
	return nil
}

func (p *Plugin) OnDeactivate() error {
	if job := GetBackgroundJob(); job != nil {
		job.Done <- true
	}

	if p.DB != nil {
		p.DB.Close()
	}

	return nil
}

// handles HTTP requests.
func (p *Plugin) ServeHTTP(c *plugin.Context, w http.ResponseWriter, r *http.Request) {
	// Paths can hold calendar feed tokens, so only the method is logged here.
	defer p.recoverPanic("HTTP "+r.Method, func() { errorResponse(w, SomethingWentWrong) })

	// Log all incoming requests to the plugin for debugging
	p.API.LogDebug("Plugin HTTP request",
		"method", r.Method,
		"path", r.URL.Path,
		"user-agent", r.Header.Get("User-Agent"))

	ctx := context.WithValue(r.Context(), pluginContextKey, c)
	r = r.Clone(ctx)
	p.router.ServeHTTP(w, r)
}
