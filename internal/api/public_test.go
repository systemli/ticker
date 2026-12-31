package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/suite"
	"github.com/systemli/ticker/internal/config"
	"github.com/systemli/ticker/internal/storage"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const publicOrigin = "https://example.org"

// PublicTestSuite covers the public endpoints with all middlewares and a real storage.
type PublicTestSuite struct {
	suite.Suite
	db     *gorm.DB
	store  *storage.SqlStorage
	server *Server
	token  string
	ticker storage.Ticker
}

func (s *PublicTestSuite) SetupTest() {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s/test.db", s.T().TempDir())), &gorm.Config{TranslateError: true})
	s.Require().NoError(err)
	s.Require().NoError(storage.MigrateDB(db))
	s.db = db
	s.token = ""
	s.store = storage.NewSqlStorage(db, s.T().TempDir())
	s.server = API(config.LoadConfig(""), s.store)

	s.ticker = storage.Ticker{Title: "Secret title", Active: true, Websites: []storage.TickerWebsite{{Origin: publicOrigin}}}
	s.Require().NoError(s.store.SaveTicker(&s.ticker))
	s.Require().NoError(s.store.SaveMessage(&storage.Message{TickerID: s.ticker.ID, Text: "Secret message"}))
}

func (s *PublicTestSuite) get(path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Origin", publicOrigin)
	s.server.Router.ServeHTTP(w, req)

	return w
}

func (s *PublicTestSuite) TestInactiveTicker() {
	s.Contains(s.get("/v1/feed").Body.String(), "Secret message")
	s.SetupTest()
	s.Require().NoError(s.db.Model(&s.ticker).Update("active", false).Error)

	for _, path := range []string{"/v1/init", "/v1/timeline", "/v1/feed", "/v1/feed?format=atom", "/v1/manifest.json", "/v1/ws"} {
		s.NotContains(s.get(path).Body.String(), "Secret", path)
	}
}

func (s *PublicTestSuite) admin(method, path, body string) *httptest.ResponseRecorder {
	if s.token == "" {
		user, err := storage.NewUser("admin@example.org", "password")
		s.Require().NoError(err)
		user.IsSuperAdmin = true
		s.Require().NoError(s.store.SaveUser(&user))

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/admin/login", strings.NewReader(`{"username":"admin@example.org","password":"password"}`))
		req.Header.Set("Content-Type", "application/json")
		s.server.Router.ServeHTTP(w, req)
		var login struct{ Token string }
		s.Require().NoError(json.Unmarshal(w.Body.Bytes(), &login))
		s.token = login.Token
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/v1/admin/tickers/1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.token)
	s.server.Router.ServeHTTP(w, req)
	s.Equal(http.StatusOK, w.Code, w.Body.String())

	return w
}

func (s *PublicTestSuite) TestChangesAreVisibleImmediately() {
	s.NotContains(s.get("/v1/timeline").Body.String(), "New message")
	s.NotContains(s.get("/v1/feed").Body.String(), "New message")
	s.admin(http.MethodPost, "/messages", `{"text":"New message"}`)
	s.Contains(s.get("/v1/timeline").Body.String(), "New message")
	s.Contains(s.get("/v1/feed").Body.String(), "New message")

	s.admin(http.MethodDelete, "/messages/1", "")
	s.NotContains(s.get("/v1/timeline").Body.String(), "Secret message")
	s.NotContains(s.get("/v1/feed").Body.String(), "Secret message")

	s.Contains(s.get("/v1/init").Body.String(), "Secret title")
	s.admin(http.MethodPut, "", `{"title":"Secret title","active":false}`)
	s.NotContains(s.get("/v1/init").Body.String(), "Secret title")
	s.admin(http.MethodPut, "", `{"title":"Secret title","active":true}`)
	s.Contains(s.get("/v1/init").Body.String(), "Secret title")
}

func (s *PublicTestSuite) TestRemovedOriginsAreNotCached() {
	for name, request := range map[string]func(){
		"replace websites": func() { s.admin(http.MethodPut, "/websites", `{"websites":[{"origin":"https://new.example.org"}]}`) },
		"delete websites":  func() { s.admin(http.MethodDelete, "/websites", "") },
		"reset":            func() { s.admin(http.MethodPut, "/reset", "") },
		"delete":           func() { s.admin(http.MethodDelete, "", "") },
	} {
		s.Run(name, func() {
			s.SetupTest()
			for _, path := range []string{"/v1/init", "/v1/timeline", "/v1/feed"} {
				s.Contains(s.get(path).Body.String(), "Secret")
			}

			request()

			for _, path := range []string{"/v1/init", "/v1/timeline", "/v1/feed"} {
				s.NotContains(s.get(path).Body.String(), "Secret", path)
			}
		})
	}
}

func (s *PublicTestSuite) TestDeactivationWithOpenConnection() {
	server := httptest.NewServer(s.server.Router)
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+server.URL[4:]+"/v1/ws", http.Header{"Origin": []string{publicOrigin}})
	s.Require().NoError(err)
	defer func() { _ = conn.Close() }()

	s.admin(http.MethodPut, "", `{"title":"Secret title","active":false}`)
	s.admin(http.MethodPost, "/messages", `{"text":"Unpublished"}`)
	s.admin(http.MethodDelete, "/messages/1", "")

	s.NoError(conn.SetReadDeadline(time.Now().Add(5 * time.Second)))
	_, message, err := conn.ReadMessage()
	s.NoError(err)
	s.Contains(string(message), "message_deleted")
}

func (s *PublicTestSuite) TestUnknownOrigin() {
	for _, path := range []string{"/v1/init", "/v1/timeline", "/v1/feed", "/v1/manifest.json"} {
		w := s.get(path + "?origin=https://unknown.example")

		s.Equal(http.StatusOK, w.Code)
		s.True(json.Valid(w.Body.Bytes()), "%s: %s", path, w.Body.String())
	}
}

func (s *PublicTestSuite) TestStorageErrorIsNotCached() {
	fail := true
	s.Require().NoError(s.db.Callback().Query().Before("gorm:query").Register("fail", func(tx *gorm.DB) {
		if fail {
			_ = tx.AddError(fmt.Errorf("connection refused"))
		}
	}))

	paths := []string{"/v1/init", "/v1/timeline", "/v1/feed"}
	for _, path := range paths {
		s.Equal(http.StatusServiceUnavailable, s.get(path).Code, path)
	}

	fail = false
	for _, path := range paths {
		w := s.get(path)
		s.Equal(http.StatusOK, w.Code, path)
		s.Contains(w.Body.String(), "Secret", path)
	}
}

func TestPublicTestSuite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	suite.Run(t, new(PublicTestSuite))
}
