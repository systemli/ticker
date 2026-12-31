package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jwt "github.com/appleboy/gin-jwt/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/systemli/ticker/internal/api/response"
	"github.com/systemli/ticker/internal/storage"
	"gorm.io/gorm"
)

type AuthTestSuite struct {
	suite.Suite
}

func (s *AuthTestSuite) SetupTest() {
	gin.SetMode(gin.TestMode)
}

func (s *AuthTestSuite) TestAuthenticator() {
	s.Run("when form is empty", func() {
		mockStorage := &storage.MockStorage{}
		authenticator := Authenticator(mockStorage)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{}`))

		_, err := authenticator(c)
		s.Error(err)
		s.Equal("missing Username or Password", err.Error())
	})

	s.Run("when user is not found", func() {
		mockStorage := &storage.MockStorage{}
		mockStorage.On("FindUserByEmail", mock.Anything, mock.Anything).Return(storage.User{}, errors.New("not found"))

		authenticator := Authenticator(mockStorage)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"username": "user@systemli.org", "password": "password"}`))
		c.Request.Header.Set("Content-Type", "application/json")

		_, err := authenticator(c)
		s.Error(err)
		s.Equal("not found", err.Error())
	})

	s.Run("when user is found", func() {
		user, err := storage.NewUser("user@systemli.org", "password")
		s.NoError(err)

		mockStorage := &storage.MockStorage{}
		mockStorage.On("FindUserByEmail", mock.Anything, mock.Anything).Return(user, nil)
		mockStorage.On("SaveUserLastLogin", mock.Anything).Return(nil)
		authenticator := Authenticator(mockStorage)

		s.Run("with correct password", func() {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"username": "user@systemli.org", "password": "password"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			user, err := authenticator(c)

			s.NoError(err)
			s.Equal("user@systemli.org", user.(storage.User).Email)
		})

		s.Run("with incorrect password", func() {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"username": "user@systemli.org", "password": "password1"}`))
			c.Request.Header.Set("Content-Type", "application/json")

			_, err := authenticator(c)

			s.Error(err)
			s.Equal("authentication failed", err.Error())
		})
	})
}

func (s *AuthTestSuite) TestAuthorizator() {
	s.Run("when user is not found", func() {
		mockStorage := &storage.MockStorage{}
		mockStorage.On("FindUserByID", mock.Anything).Return(storage.User{}, errors.New("not found"))
		authorizator := Authorizator(mockStorage)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())

		found := authorizator(float64(1), c)
		s.False(found)
	})

	s.Run("when user is found", func() {
		mockStorage := &storage.MockStorage{}
		mockStorage.On("FindUserByID", mock.Anything).Return(storage.User{ID: 1}, nil)
		authorizator := Authorizator(mockStorage)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())

		found := authorizator(float64(1), c)
		s.True(found)
	})

	s.Run("when the session version differs", func() {
		mockStorage := &storage.MockStorage{}
		mockStorage.On("FindUserByID", mock.Anything).Return(storage.User{ID: 1, SessionVersion: 2}, nil)
		authorizator := Authorizator(mockStorage)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())

		s.False(authorizator(float64(1), c))

		c.Set("JWT_PAYLOAD", jwt.MapClaims{"session_version": float64(1)})
		s.False(authorizator(float64(1), c))

		c.Set("JWT_PAYLOAD", jwt.MapClaims{"session_version": float64(2)})
		s.True(authorizator(float64(1), c))
	})
}

func (s *AuthTestSuite) TestUnauthorized() {
	s.Run("returns a 401 with json payload", func() {
		rr := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rr)
		c.Request = httptest.NewRequest(http.MethodGet, "/login", nil)

		Unauthorized(c, 403, "unauthorized")

		err := json.Unmarshal(rr.Body.Bytes(), &response.Response{})
		s.NoError(err)
		s.Equal(401, rr.Code)
	})
}

func (s *AuthTestSuite) TestFillClaims() {
	s.Run("when user is empty", func() {
		claims := FillClaim("empty")
		s.Equal(jwt.MapClaims{}, claims)
	})

	s.Run("when user is valid", func() {
		user := storage.User{ID: 1, Email: "user@systemli.org", IsSuperAdmin: true, SessionVersion: 3}
		claims := FillClaim(user)

		s.InDelta(time.Now().Unix(), claims["auth_time"], 5)
		delete(claims, "auth_time")

		s.Equal(jwt.MapClaims{"id": 1, "email": "user@systemli.org", "roles": []string{"user", "admin"}, "session_version": 3}, claims)
	})
}

func (s *AuthTestSuite) TestSession() {
	user, err := storage.NewUser("user@systemli.org", "password")
	s.NoError(err)
	user.ID = 1

	store := &storage.MockStorage{}
	store.On("FindUserByEmail", mock.Anything, mock.Anything).Return(func(string, ...func(*gorm.DB) *gorm.DB) (storage.User, error) { return user, nil })
	store.On("FindUserByID", mock.Anything).Return(func(int, ...func(*gorm.DB) *gorm.DB) (storage.User, error) { return user, nil })
	store.On("SaveUserLastLogin", mock.Anything).Return(nil)

	middleware := AuthMiddleware(store, "secret")
	r := gin.New()
	r.POST("/login", middleware.LoginHandler)
	admin := r.Group("/admin", middleware.MiddlewareFunc())
	admin.GET("/refresh_token", middleware.RefreshHandler)

	request := func(method, path, token, body string) (int, string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		r.ServeHTTP(w, req)

		var res struct {
			Token string `json:"token"`
		}
		s.NoError(json.Unmarshal(w.Body.Bytes(), &res))
		return w.Code, res.Token
	}

	s.Run("lasts 7 days from the login, also when refreshed", func() {
		loginTime := time.Now().Add(-6 * 24 * time.Hour)
		claims := FillClaim(user)
		claims["auth_time"] = loginTime.Unix()
		middleware.PayloadFunc = func(interface{}) jwt.MapClaims { return claims }
		defer func() { middleware.PayloadFunc = FillClaim }()

		token, expire, err := middleware.TokenGenerator(user)
		s.NoError(err)
		s.WithinDuration(loginTime.Add(7*24*time.Hour), expire, 5*time.Second)

		code, refreshed := request(http.MethodGet, "/admin/refresh_token", token, "")
		s.Equal(http.StatusOK, code)
		parsed, err := middleware.ParseTokenString(refreshed)
		s.NoError(err)
		s.InDelta(expire.Unix(), jwt.ExtractClaimsFromToken(parsed)["exp"], 5)

		claims["auth_time"] = time.Now().Add(-8 * 24 * time.Hour).Unix()
		token, _, err = middleware.TokenGenerator(user)
		s.NoError(err)
		code, _ = request(http.MethodGet, "/admin/refresh_token", token, "")
		s.Equal(http.StatusUnauthorized, code)
	})

	s.Run("ends when the password is changed", func() {
		code, token := request(http.MethodPost, "/login", "", `{"username": "user@systemli.org", "password": "password"}`)
		s.Equal(http.StatusOK, code)

		code, refreshed := request(http.MethodGet, "/admin/refresh_token", token, "")
		s.Equal(http.StatusOK, code)

		s.NoError(user.UpdatePassword("new password"))

		code, _ = request(http.MethodGet, "/admin/refresh_token", token, "")
		s.Equal(http.StatusUnauthorized, code)
		code, _ = request(http.MethodGet, "/admin/refresh_token", refreshed, "")
		s.Equal(http.StatusUnauthorized, code)

		code, token = request(http.MethodPost, "/login", "", `{"username": "user@systemli.org", "password": "new password"}`)
		s.Equal(http.StatusOK, code)
		code, _ = request(http.MethodGet, "/admin/refresh_token", token, "")
		s.Equal(http.StatusOK, code)
	})
}

func TestAuthTestSuite(t *testing.T) {
	suite.Run(t, new(AuthTestSuite))
}
