package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/systemli/ticker/internal/api/helper"
	"github.com/systemli/ticker/internal/api/response"
	"gorm.io/gorm"
)

func (h *handler) GetInit(c *gin.Context) {
	settings := response.Settings{}
	origin, err := helper.GetOrigin(c)
	if err != nil {
		c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": nil, "settings": settings}))
		return
	}

	ticker, err := h.storage.FindTickerByOrigin(origin)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusServiceUnavailable, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	if err != nil {
		// Aborted responses are not cached, otherwise anyone can fill the memory with unknown origins
		c.Abort()
	} else {
		helper.SetKnownOrigin(c)
	}

	if err != nil || !ticker.Active {
		settings.InactiveSettings = h.storage.GetInactiveSettings()
		c.JSON(http.StatusOK, response.SuccessResponse(map[string]interface{}{"ticker": nil, "settings": settings}))
		return
	}

	data := map[string]interface{}{"ticker": response.InitTickerResponse(ticker), "settings": settings}
	c.JSON(http.StatusOK, response.SuccessResponse(data))
}
