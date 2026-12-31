package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/systemli/ticker/internal/api/helper"
	"github.com/systemli/ticker/internal/api/response"
	"github.com/systemli/ticker/internal/storage"
)

type userTickerParam struct {
	ID int `json:"id"`
}

func (h *handler) findUserTickers(params []userTickerParam) ([]storage.Ticker, error) {
	ids := make([]int, 0, len(params))
	for _, param := range params {
		ids = append(ids, param.ID)
	}

	return h.storage.FindTickersByIDs(ids)
}

func (h *handler) GetUsers(c *gin.Context) {
	//TODO: Discuss need of Pagination
	filter := storage.NewUserFilter(c.Request)
	users, err := h.storage.FindUsers(filter, storage.WithTickers())
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.UserNotFound))
		return
	}

	data := map[string]interface{}{"users": response.UsersResponse(users)}
	c.JSON(http.StatusOK, response.SuccessResponse(data))
}

func (h *handler) GetUser(c *gin.Context) {
	me, _ := helper.Me(c)
	user, err := helper.User(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	if !helper.IsAdmin(c) && user.ID != me.ID {
		c.JSON(http.StatusForbidden, response.ErrorResponse(response.CodeInsufficientPermissions, response.InsufficientPermissions))
		return
	}

	data := map[string]interface{}{"user": response.UserResponse(user)}
	c.JSON(http.StatusOK, response.SuccessResponse(data))
}

func (h *handler) PostUser(c *gin.Context) {
	var body struct {
		Email        string            `json:"email,omitempty" binding:"required" validate:"email"`
		Password     string            `json:"password,omitempty" binding:"required,min=10"`
		IsSuperAdmin bool              `json:"isSuperAdmin,omitempty"`
		Tickers      []userTickerParam `json:"tickers,omitempty"`
	}

	err := c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	user, err := storage.NewUser(body.Email, body.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}
	user.IsSuperAdmin = body.IsSuperAdmin
	user.Tickers, err = h.findUserTickers(body.Tickers)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	err = h.storage.SaveUser(&user)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	data := map[string]interface{}{"user": response.UserResponse(user)}
	c.JSON(http.StatusOK, response.SuccessResponse(data))
}

func (h *handler) PutUser(c *gin.Context) {
	me, _ := helper.Me(c)
	user, err := helper.User(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	var body struct {
		Email        string            `json:"email,omitempty" validate:"email"`
		Password     string            `json:"password,omitempty" binding:"omitempty,min=10"`
		IsSuperAdmin bool              `json:"isSuperAdmin,omitempty"`
		Tickers      []userTickerParam `json:"tickers,omitempty"`
	}

	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	if body.Email != "" {
		user.Email = body.Email
	}
	if body.Password != "" {
		if err := user.UpdatePassword(body.Password); err != nil {
			c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
			return
		}
	}
	user.Tickers, err = h.findUserTickers(body.Tickers)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	// You only can set/unset other users SuperAdmin property
	if me.ID != user.ID {
		user.IsSuperAdmin = body.IsSuperAdmin
	}

	err = h.storage.SaveUser(&user)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	if body.Password != "" {
		err = h.storage.SaveUserPassword(&user)
		if err != nil {
			c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
			return
		}
	}

	data := map[string]interface{}{"user": response.UserResponse(user)}
	c.JSON(http.StatusOK, response.SuccessResponse(data))
}

func (h *handler) DeleteUser(c *gin.Context) {
	me, _ := helper.Me(c)
	user, err := helper.User(c)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.TickerNotFound))
		return
	}

	if me.ID == user.ID {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, "self deletion is forbidden"))
		return
	}

	err = h.storage.DeleteUser(user)
	if err != nil {
		c.JSON(http.StatusNotFound, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	c.JSON(http.StatusOK, response.SuccessResponse(nil))
}

func (h *handler) PutMe(c *gin.Context) {
	me, err := helper.Me(c)
	if err != nil {
		c.JSON(http.StatusForbidden, response.ErrorResponse(response.CodeDefault, response.Unauthorized))
		return
	}

	var body struct {
		Password    string `json:"password" binding:"required"`
		NewPassword string `json:"newPassword" binding:"required,min=10"`
	}

	err = c.Bind(&body)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	if !me.Authenticate(body.Password) {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.PasswordError))
		return
	}

	err = me.UpdatePassword(body.NewPassword)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.FormError))
		return
	}

	err = h.storage.SaveUserPassword(&me)
	if err != nil {
		c.JSON(http.StatusBadRequest, response.ErrorResponse(response.CodeDefault, response.StorageError))
		return
	}

	data := map[string]interface{}{"user": response.UserResponse(me)}
	c.JSON(http.StatusOK, response.SuccessResponse(data))
}
