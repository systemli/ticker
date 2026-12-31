package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/h2non/gock"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/suite"
	"github.com/systemli/ticker/internal/config"
	"github.com/systemli/ticker/internal/storage"
	"gorm.io/gorm"
)

// SignalGroupLifecycleTestSuite goes through the router with a real database,
// as the handlers rely on the ticker being prefetched with its associations.
type SignalGroupLifecycleTestSuite struct {
	suite.Suite
	db     *gorm.DB
	store  *storage.SqlStorage
	server *Server
	token  string
	ticker storage.Ticker
}

func (s *SignalGroupLifecycleTestSuite) SetupTest() {
	gin.SetMode(gin.TestMode)
	gock.DisableNetworking()

	db, err := storage.OpenGormDB("sqlite", filepath.Join(s.T().TempDir(), "ticker.db"), logrus.New())
	s.Require().NoError(err)
	s.Require().NoError(storage.MigrateDB(db))
	s.db = db
	s.store = storage.NewSqlStorage(db, s.T().TempDir())
	s.server = API(config.LoadConfig(""), s.store)

	user, err := storage.NewUser("admin@example.org", "password")
	s.Require().NoError(err)
	user.IsSuperAdmin = true
	s.Require().NoError(s.store.SaveUser(&user))

	s.Require().NoError(s.store.SaveSignalGroupSettings(storage.SignalGroupSettings{
		ApiUrl:  "https://signal-cli.example.org/api/v1/rpc",
		Account: "+1234567890",
	}))

	s.ticker = storage.Ticker{Title: "Example", SignalGroup: storage.TickerSignalGroup{Active: true, GroupID: "sample-group-id"}}
	s.Require().NoError(s.store.SaveTicker(&s.ticker))

	w := s.request(http.MethodPost, "/v1/admin/login", `{"username":"admin@example.org","password":"password"}`)
	var res struct {
		Token string `json:"token"`
	}
	s.Require().NoError(json.Unmarshal(w.Body.Bytes(), &res))
	s.Require().NotEmpty(res.Token)
	s.token = res.Token
}

func (s *SignalGroupLifecycleTestSuite) TearDownTest() {
	gock.Off()
	if db, err := s.db.DB(); err == nil {
		_ = db.Close()
	}
}

func (s *SignalGroupLifecycleTestSuite) request(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Authorization", "Bearer "+s.token)
	w := httptest.NewRecorder()
	s.server.Router.ServeHTTP(w, req)
	return w
}

func (s *SignalGroupLifecycleTestSuite) mockEndGroup() {
	for _, method := range []string{"terminateGroup", "quitGroup"} {
		gock.New("https://signal-cli.example.org").
			Post("/api/v1/rpc").
			BodyString(`"method":"` + method + `"`).
			Reply(200).
			JSON(map[string]any{"jsonrpc": "2.0", "result": map[string]any{"timestamp": 1}, "id": 1})
	}
}

func (s *SignalGroupLifecycleTestSuite) signalGroups() int64 {
	var count int64
	s.Require().NoError(s.db.Model(&storage.TickerSignalGroup{}).Count(&count).Error)
	return count
}

func (s *SignalGroupLifecycleTestSuite) TestDeleteEndsGroup() {
	s.mockEndGroup()

	w := s.request(http.MethodDelete, "/v1/admin/tickers/1", "")
	s.Equal(http.StatusOK, w.Code)
	s.True(gock.IsDone())
	s.Zero(s.signalGroups())
}

func (s *SignalGroupLifecycleTestSuite) TestResetEndsGroup() {
	s.mockEndGroup()

	w := s.request(http.MethodPut, "/v1/admin/tickers/1/reset", "")
	s.Equal(http.StatusOK, w.Code)
	s.True(gock.IsDone())
	s.Zero(s.signalGroups())
}

func (s *SignalGroupLifecycleTestSuite) TestDeleteAndResetAreBlockedWhenGroupCannotBeEnded() {
	for method, path := range map[string]string{
		http.MethodDelete: "/v1/admin/tickers/1",
		http.MethodPut:    "/v1/admin/tickers/1/reset",
	} {
		gock.New("https://signal-cli.example.org").Post("/api/v1/rpc").Reply(500)

		w := s.request(method, path, "")
		s.Equal(http.StatusBadRequest, w.Code)
		s.Contains(w.Body.String(), "unable to delete signal group")
		s.Equal(int64(1), s.signalGroups())
	}
}

func (s *SignalGroupLifecycleTestSuite) TestDeleteWhenSignalIsNotConfigured() {
	s.Require().NoError(s.store.SaveSignalGroupSettings(storage.SignalGroupSettings{}))

	w := s.request(http.MethodDelete, "/v1/admin/tickers/1", "")
	s.Equal(http.StatusOK, w.Code)
	s.Zero(s.signalGroups())
}

func (s *SignalGroupLifecycleTestSuite) TestToggleIsPersisted() {
	w := s.request(http.MethodPut, "/v1/admin/tickers/1/signal_group", `{"active":false}`)
	s.Equal(http.StatusOK, w.Code)

	var group storage.TickerSignalGroup
	s.Require().NoError(s.db.First(&group).Error)
	s.False(group.Active)
	s.Equal("sample-group-id", group.GroupID)
}

func TestSignalGroupLifecycleTestSuite(t *testing.T) {
	suite.Run(t, new(SignalGroupLifecycleTestSuite))
}
