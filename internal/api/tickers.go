package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mattn/go-mastodon"
	"github.com/systemli/ticker/internal/api/helper"
	"github.com/systemli/ticker/internal/api/middleware/response_cache"
	"github.com/systemli/ticker/internal/api/response"
	"github.com/systemli/ticker/internal/bluesky"
	"github.com/systemli/ticker/internal/signal"
	"github.com/systemli/ticker/internal/storage"
	"gorm.io/gorm"
)

type TickerParam struct {
	Title       string `json:"title" binding:"required"`
	Description string `json:"description"`
	Active      bool   `json:"active"`

	Information TickerInformationParam `json:"information"`
	Location    TickerLocationParam    `json:"location"`
}

type TickerInformationParam struct {
	Author    string `json:"author"`
	URL       string `json:"url"`
	Email     string `json:"email"`
	Twitter   string `json:"twitter"`
	Facebook  string `json:"facebook"`
	Instagram string `json:"instagram"`
	Threads   string `json:"threads"`
	Telegram  string `json:"telegram"`
	Mastodon  string `json:"mastodon"`
	Bluesky   string `json:"bluesky"`
}

type TickerLocationParam struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type TickerUsersParam struct {
	Users []struct {
		ID int `json:"id"`
	} `json:"users" binding:"required"`
}

type TickerWebsitesParam struct {
	Websites []TickerWebsiteParam `json:"websites" binding:"required"`
}

type TickerWebsiteParam struct {
	ID     int    `json:"id"`
	Origin string `json:"origin" binding:"required"`
}

func (h *handler) GetTickers(c *gin.Context) {
	me, err := helper.Me(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.UserNotFound))
		return
	}

	filter := storage.NewTickerFilter(c.Request)
	tickers, err := h.storage.FindTickersByUser(me, filter, storage.WithPreload())
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"tickers": response.TickersResponse(tickers, h.getBotUsername())}))
}

func (h *handler) GetTicker(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) GetTickerUsers(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	users, _ := h.storage.FindUsersByTicker(ticker)

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"users": response.UsersResponse(users)}))
}

func (h *handler) PostTicker(c *gin.Context) {
	ticker := storage.NewTicker()
	err := updateTicker(&ticker, c)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	err = h.storage.SaveTicker(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) PutTicker(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	err = updateTicker(&ticker, c)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	err = h.storage.SaveTicker(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	// An unreachable bridge must not prevent editing the ticker
	_ = h.bridges.Update(ticker)

	h.clearCache(ticker.Websites)

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) PutTickerUsers(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	var body TickerUsersParam
	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	userIds := make([]int, 0)
	for _, user := range body.Users {
		userIds = append(userIds, user.ID)
	}
	users, err := h.storage.FindUsersByIDs(userIds)
	if err != nil {
		c.JSON(http.StatusInternalServerError, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	err = h.storage.SaveTickerUsers(&ticker, users)
	if err != nil {
		c.JSON(http.StatusInternalServerError, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"users": response.UsersResponse(users)}))
}

func (h *handler) PutTickerWebsites(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	var body TickerWebsitesParam
	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	websites := make([]storage.TickerWebsite, 0)
	for _, website := range body.Websites {
		origin, err := helper.NormalizeOrigin(website.Origin)
		if err != nil {
			c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
			return
		}
		websites = append(websites, storage.TickerWebsite{Origin: origin})
	}

	previous := ticker.Websites
	if len(websites) == 0 {
		err = h.storage.DeleteTickerWebsites(&ticker)
	} else {
		err = h.storage.SaveTickerWebsites(&ticker, websites)
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.WebsiteInUse))
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	h.clearCache(slices.Concat(previous, ticker.Websites))

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) DeleteTickerWebsites(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	websites := ticker.Websites
	err = h.storage.DeleteTickerWebsites(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	h.clearCache(websites)

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) PutTickerTelegram(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	var body storage.TickerTelegram
	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeNotFound, response.FormError))
		return
	}

	ticker.Telegram.Active = body.Active
	if body.ChannelName != "" {
		ticker.Telegram.ChannelName = body.ChannelName
	}

	err = h.storage.SaveTelegram(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) DeleteTickerTelegram(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	err = h.storage.DeleteTelegram(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) PutTickerMastodon(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	var body storage.TickerMastodon
	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeNotFound, response.FormError))
		return
	}

	if body.Secret != "" || body.Token != "" || body.AccessToken != "" || body.Server != "" {
		client := mastodon.NewClient(&mastodon.Config{
			Server:       body.Server,
			ClientID:     body.Token,
			ClientSecret: body.Secret,
			AccessToken:  body.AccessToken,
		})

		account, err := client.GetAccountCurrentUser(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeBadCredentials, response.MastodonError))
			return
		}

		ticker.Mastodon.Server = body.Server
		ticker.Mastodon.Secret = body.Secret
		ticker.Mastodon.Token = body.Token
		ticker.Mastodon.AccessToken = body.AccessToken
		ticker.Mastodon.User = storage.MastodonUser{
			Username:    account.Username,
			Avatar:      account.Avatar,
			DisplayName: account.DisplayName,
		}
	}

	ticker.Mastodon.Active = body.Active

	err = h.storage.SaveMastodon(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) DeleteTickerMastodon(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	err = h.storage.DeleteMastodon(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) PutTickerBluesky(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	var body struct {
		Active bool   `json:"active"`
		Handle string `json:"handle"`
		AppKey string `json:"appKey"`
		// Missing when the integration is only paused or resumed
		ReplyRestriction *string `json:"replyRestriction"`
	}
	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeNotFound, response.FormError))
		return
	}

	if body.Handle != "" && body.AppKey != "" {
		_, err = bluesky.Authenticate(body.Handle, body.AppKey)
		if err != nil {
			c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeBadCredentials, response.BlueskyError))
			return
		}

		ticker.Bluesky.Handle = body.Handle
		ticker.Bluesky.AppKey = body.AppKey
	}
	ticker.Bluesky.Active = body.Active
	if body.ReplyRestriction != nil {
		ticker.Bluesky.ReplyRestriction = *body.ReplyRestriction
	}

	err = h.storage.SaveBluesky(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) DeleteTickerBluesky(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	err = h.storage.DeleteBluesky(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) PutTickerSignalGroup(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	var body storage.TickerSignalGroup
	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeNotFound, response.FormError))
		return
	}

	groupClient := signal.NewGroupClientFromSettings(h.storage.GetSignalGroupSettings())
	created := !ticker.SignalGroup.Connected()
	if created {
		err = groupClient.CreateGroup(&ticker)
		if err != nil {
			log.WithError(err).WithField("ticker_id", ticker.ID).Error("failed to create signal group")
			c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.SignalGroupError))
			return
		}
	}
	ticker.SignalGroup.Active = body.Active

	err = h.storage.SaveSignalGroup(&ticker)
	if err != nil {
		if created {
			if endErr := groupClient.EndGroup(ticker.SignalGroup.GroupID); endErr != nil {
				log.WithError(endErr).WithField("group_id", ticker.SignalGroup.GroupID).Error("failed to clean up signal group")
			}
		}
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) DeleteTickerSignalGroup(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	groupClient := signal.NewGroupClientFromSettings(h.storage.GetSignalGroupSettings())
	err = groupClient.EndGroup(ticker.SignalGroup.GroupID)
	if err != nil {
		log.WithError(err).Error("failed to end signal group")
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.SignalGroupError))
		return
	}

	err = h.storage.DeleteSignalGroup(&ticker)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

func (h *handler) PutTickerSignalGroupAdmin(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	if !ticker.SignalGroup.Connected() {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.SignalGroupNotConnected))
		return
	}

	var body struct {
		Number string `json:"number" binding:"required"`
	}

	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeNotFound, response.FormError))
		return
	}

	settings := h.storage.GetSignalGroupSettings()
	groupClient := signal.NewGroupClientFromSettings(settings)
	err = groupClient.AddAdminMember(ticker.SignalGroup.GroupID, body.Number)
	if err != nil {
		log.WithError(err).Error("failed to add member")
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.SignalGroupError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{}))
}

func (h *handler) DeleteTicker(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	err = h.endSignalGroup(ticker)
	if err != nil {
		log.WithError(err).WithField("ticker_id", ticker.ID).Error("failed to end signal group")
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.SignalGroupDeleteError))
		return
	}

	websites := ticker.Websites
	err = h.storage.DeleteTicker(&ticker)
	if err != nil {
		c.JSON(http.StatusInternalServerError, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	h.clearCache(websites)

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{}))
}

func (h *handler) DeleteTickerUser(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	userID, err := strconv.Atoi(c.Param("userID"))
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.UserIdentifierMissing))
		return
	}

	user, err := h.storage.FindUserByID(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.UserNotFound))
		return
	}

	err = h.storage.DeleteTickerUser(&ticker, &user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"users": response.UsersResponse(ticker.Users)}))
}

func (h *handler) ResetTicker(c *gin.Context) {
	ticker, err := helper.Ticker(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	err = h.endSignalGroup(ticker)
	if err != nil {
		log.WithError(err).WithField("ticker_id", ticker.ID).Error("failed to end signal group")
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.SignalGroupDeleteError))
		return
	}

	websites := ticker.Websites
	err = h.storage.ResetTicker(&ticker)
	if err != nil {
		c.JSON(http.StatusInternalServerError, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	h.clearCache(websites)

	c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": response.TickerResponse(ticker, h.getBotUsername())}))
}

// endSignalGroup ends the Signal group of a ticker that is about to be deleted
// or reset. Without Signal settings the group is unreachable, which must not
// make the ticker undeletable.
func (h *handler) endSignalGroup(ticker storage.Ticker) error {
	if !ticker.SignalGroup.Connected() {
		return nil
	}

	settings := h.storage.GetSignalGroupSettings()
	if !settings.Enabled() {
		log.WithField("ticker_id", ticker.ID).WithField("group_id", ticker.SignalGroup.GroupID).Warn("signal is not configured, leaving signal group behind")
		return nil
	}

	return signal.NewGroupClientFromSettings(settings).EndGroup(ticker.SignalGroup.GroupID)
}

// clearCache removes the cached public responses for the given websites
func (h *handler) clearCache(websites []storage.TickerWebsite) {
	h.cache.Range(func(key, value interface{}) bool {
		for _, website := range websites {
			if strings.HasPrefix(key.(string), response_cache.KeyPrefix(website.Origin)) {
				h.cache.Delete(key)
			}
		}
		return true
	})
}

func updateTicker(t *storage.Ticker, c *gin.Context) error {
	var body TickerParam
	err := c.Bind(&body)
	if err != nil {
		return err
	}

	t.Title = body.Title
	t.Description = body.Description
	t.Active = body.Active
	t.Information.Author = body.Information.Author
	t.Information.URL = body.Information.URL
	t.Information.Email = body.Information.Email
	t.Information.Twitter = body.Information.Twitter
	t.Information.Facebook = body.Information.Facebook
	t.Information.Instagram = body.Information.Instagram
	t.Information.Threads = body.Information.Threads
	t.Information.Telegram = body.Information.Telegram
	t.Information.Mastodon = body.Information.Mastodon
	t.Information.Bluesky = body.Information.Bluesky
	t.Location.Lat = body.Location.Lat
	t.Location.Lon = body.Location.Lon

	return nil
}

// getBotUsername retrieves the Telegram bot username from settings
func (h *handler) getBotUsername() string {
	telegramSettings := h.storage.GetTelegramSettings()
	return telegramSettings.BotUsername
}
