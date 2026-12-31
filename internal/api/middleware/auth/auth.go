package auth

import (
	"crypto/rand"
	"errors"
	"net/http"
	"time"

	jwt "github.com/appleboy/gin-jwt/v2"
	"github.com/gin-gonic/gin"
	gojwt "github.com/golang-jwt/jwt/v4"
	"github.com/systemli/ticker/internal/api/response"
	"github.com/systemli/ticker/internal/logger"
	"github.com/systemli/ticker/internal/storage"
)

var log = logger.GetWithPackage("auth")

const (
	// sessionLifetime counts from the login. Refreshing a token does not extend it.
	sessionLifetime = 7 * 24 * time.Hour

	sessionVersionClaim = "session_version"
	loginTimeClaim      = "auth_time"
)

func AuthMiddleware(s storage.Storage, secret string) *jwt.GinJWTMiddleware {
	config := &jwt.GinJWTMiddleware{
		Realm:         "ticker admin",
		Key:           []byte(secret),
		TimeoutFunc:   remainingLifetime,
		MaxRefresh:    sessionLifetime,
		Authenticator: Authenticator(s),
		Authorizator:  Authorizator(s),
		Unauthorized:  Unauthorized,
		PayloadFunc:   FillClaim,
		TimeFunc:      time.Now,
		TokenLookup:   "header: Authorization",
		IdentityKey:   "id",
	}

	middleware, err := jwt.New(config)
	if err != nil {
		log.WithError(err).Fatal()
	}

	return middleware
}

func remainingLifetime(data interface{}) time.Duration {
	// Not the MapClaims of gin-jwt, it passes the type of the underlying library
	claims, _ := data.(gojwt.MapClaims)

	switch loginTime := claims[loginTimeClaim].(type) {
	case int64:
		return time.Until(time.Unix(loginTime, 0).Add(sessionLifetime))
	case float64: // parsed from a token
		return time.Until(time.Unix(int64(loginTime), 0).Add(sessionLifetime))
	default:
		return 0
	}
}

func Authenticator(s storage.Storage) func(c *gin.Context) (interface{}, error) {
	// A login with an unknown email must take as long as one with a wrong password, otherwise the
	// response time reveals which accounts exist.
	unknownUser, err := storage.NewUser("", rand.Text())
	if err != nil {
		log.WithError(err).Fatal("failed to hash the password for unknown users")
	}

	return func(c *gin.Context) (interface{}, error) {
		type login struct {
			Username string `form:"username" json:"username" binding:"required"`
			Password string `form:"password" json:"password" binding:"required"`
		}

		var form login
		if err := c.ShouldBind(&form); err != nil {
			return "", jwt.ErrMissingLoginValues
		}

		user, err := s.FindUserByEmail(form.Username)
		if err != nil {
			log.WithError(err).Debug("user not found")
			unknownUser.Authenticate(form.Password)
			return "", err
		}

		if user.Authenticate(form.Password) {
			user.LastLogin = time.Now()
			if err = s.SaveUserLastLogin(&user); err != nil {
				log.WithError(err).Error("failed to save user")
			}

			return user, nil
		}

		return "", errors.New("authentication failed")
	}
}

func Authorizator(s storage.Storage) func(data interface{}, c *gin.Context) bool {
	return func(data interface{}, c *gin.Context) bool {
		id := int(data.(float64))

		user, err := s.FindUserByID(id)
		if err != nil {
			log.WithError(err).WithField("data", data).Debug("user not found")
			return false
		}

		// Tokens issued before the claim was introduced belong to version 0
		sessionVersion, _ := jwt.ExtractClaims(c)[sessionVersionClaim].(float64)

		return user.ID != 0 && int(sessionVersion) == user.SessionVersion
	}
}

func Unauthorized(c *gin.Context, code int, message string) {
	// The middleware uses 403 only when the Authorizator rejects the session. Clients have to
	// log in again, like with an expired token.
	if code == http.StatusForbidden {
		code = http.StatusUnauthorized
	}

	log.WithFields(map[string]interface{}{"code": code, "message": message, "url": c.Request.URL.String()}).Debug("unauthorized")
	c.JSON(code, response.ErrorResponse(response.CodeBadCredentials, response.Unauthorized))
}

func FillClaim(data interface{}) jwt.MapClaims {
	if u, ok := data.(storage.User); ok {
		return jwt.MapClaims{
			"id":                u.ID,
			"email":             u.Email,
			"roles":             roles(u),
			sessionVersionClaim: u.SessionVersion,
			loginTimeClaim:      time.Now().Unix(),
		}
	}

	return jwt.MapClaims{}
}

func roles(u storage.User) []string {
	roles := []string{"user"}

	if u.IsSuperAdmin {
		roles = append(roles, "admin")
	}

	return roles
}
