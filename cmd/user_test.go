package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/systemli/ticker/internal/storage"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestUserChangePasswordKeepsTickers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:user_password?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, storage.MigrateDB(db))

	previousStore := store
	t.Cleanup(func() { store, email, password = previousStore, "", "" })
	store = storage.NewSqlStorage(db, "")

	user, err := storage.NewUser("user@systemli.org", "password")
	require.NoError(t, err)
	user.Tickers = []storage.Ticker{{Title: "Ticker"}}
	require.NoError(t, store.SaveUser(&user))

	email, password = user.Email, "new password"
	userChangePasswordCmd.Run(userChangePasswordCmd, nil)

	user, err = store.FindUserByEmail(user.Email, storage.WithTickers())
	require.NoError(t, err)
	assert.True(t, user.Authenticate("new password"))
	assert.Len(t, user.Tickers, 1)
}
