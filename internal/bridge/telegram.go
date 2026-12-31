package bridge

import (
	"errors"
	"net/http"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/systemli/ticker/internal/config"
	"github.com/systemli/ticker/internal/storage"
)

type TelegramBridge struct {
	config  config.Config
	storage storage.Storage
}

func (tb *TelegramBridge) Update(ticker storage.Ticker) error {
	return nil
}

func (tb *TelegramBridge) Send(ticker storage.Ticker, message *storage.Message) error {
	if ticker.Telegram.ChannelName == "" || !ticker.Telegram.Active {
		return nil
	}

	// Get Telegram token from database settings
	telegramSettings := tb.storage.GetTelegramSettings()
	if telegramSettings.Token == "" {
		return nil
	}

	bot, err := newTelegramBot(telegramSettings.Token)
	if err != nil {
		return err
	}

	if len(message.Attachments) == 0 {
		msgConfig := tgbotapi.NewMessageToChannel(ticker.Telegram.ChannelName, message.Text)
		msg, err := bot.Send(msgConfig)
		if err != nil {
			return redactToken(err, telegramSettings.Token)
		}
		message.Telegram = storage.TelegramMeta{Messages: []tgbotapi.Message{msg}}
	} else {
		var photos []interface{}
		for _, attachment := range message.Attachments {
			upload, err := tb.storage.FindUploadByUUID(attachment.UUID)
			if err != nil {
				log.WithError(err).Error("failed to find upload")
				continue
			}

			media := tgbotapi.FilePath(upload.FullPath(tb.config.Upload.Path))
			if upload.ContentType == "image/gif" {
				photo := tgbotapi.NewInputMediaDocument(media)
				if len(photos) == 0 {
					photo.Caption = message.Text
				}
				photos = append(photos, photo)
			} else {
				photo := tgbotapi.NewInputMediaPhoto(media)
				if len(photos) == 0 {
					photo.Caption = message.Text
				}
				photos = append(photos, photo)
			}
		}

		mediaGroup := tgbotapi.MediaGroupConfig{
			ChannelUsername: ticker.Telegram.ChannelName,
			Media:           photos,
		}

		msgs, err := bot.SendMediaGroup(mediaGroup)
		if err != nil {
			return redactToken(err, telegramSettings.Token)
		}
		message.Telegram = storage.TelegramMeta{Messages: msgs}
	}

	return nil
}

func (tb *TelegramBridge) Delete(ticker storage.Ticker, message *storage.Message) error {
	if ticker.Telegram.ChannelName == "" {
		return nil
	}

	if len(message.Telegram.Messages) == 0 {
		return nil
	}

	// Get Telegram token from database settings
	telegramSettings := tb.storage.GetTelegramSettings()
	if telegramSettings.Token == "" {
		return nil
	}

	bot, err := newTelegramBot(telegramSettings.Token)
	if err != nil {
		return err
	}

	for _, message := range message.Telegram.Messages {
		deleteMessageConfig := tgbotapi.DeleteMessageConfig{MessageID: message.MessageID, ChatID: message.Chat.ID}
		_, err = bot.Request(deleteMessageConfig)
		if err != nil {
			log.WithError(redactToken(err, telegramSettings.Token)).Error("failed to delete telegram message")
			continue
		}
	}

	return nil
}

func BotUser(token string) (tgbotapi.User, error) {
	if token == "" {
		return tgbotapi.User{}, nil
	}

	bot, err := newTelegramBot(token)
	if err != nil {
		return tgbotapi.User{}, err
	}

	return bot.Self, nil
}

func newTelegramBot(token string) (*tgbotapi.BotAPI, error) {
	bot, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, &http.Client{Timeout: requestTimeout})

	return bot, redactToken(err, token)
}

// redactToken removes the token from an error. It is part of the request URL, which network errors contain.
func redactToken(err error, token string) error {
	if err == nil {
		return nil
	}

	return errors.New(strings.ReplaceAll(err.Error(), token, "[redacted]"))
}
