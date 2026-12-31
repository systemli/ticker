package signal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/systemli/ticker/internal/storage"
	"github.com/ybbus/jsonrpc/v3"
)

// Sending to large groups or with attachments is slow, so keep this generous.
const requestTimeout = 60 * time.Second

type GroupMember struct {
	Number string `json:"number"`
	Uuid   string `json:"uuid"`
}

type ListGroupsResponseGroup struct {
	GroupID         string        `json:"id"`
	Name            string        `json:"name"`
	Description     string        `json:"description"`
	Members         []GroupMember `json:"members"`
	GroupInviteLink string        `json:"groupInviteLink"`
}

type GroupClient struct {
	settings storage.SignalGroupSettings
	client   jsonrpc.RPCClient
}

func NewGroupClientFromSettings(settings storage.SignalGroupSettings) *GroupClient {
	client := ClientFromSettings(settings)
	return &GroupClient{settings, client}
}

// CreateGroup creates a group for the ticker and sets its ID and invite link.
// If the invite link can't be fetched, the new group is ended again.
func (gc *GroupClient) CreateGroup(t *storage.Ticker) error {
	var response struct {
		GroupID string `json:"groupId"`
	}
	params := gc.groupParams(t)
	err := gc.client.CallFor(context.Background(), &response, "updateGroup", &params)
	if err != nil {
		return err
	}
	if response.GroupID == "" {
		return errors.New("unable to create group")
	}

	inviteLink, err := gc.getInviteLink(response.GroupID)
	if err != nil {
		if endErr := gc.EndGroup(response.GroupID); endErr != nil {
			return fmt.Errorf("%w (failed to clean up group %s: %w)", err, response.GroupID, endErr)
		}
		return err
	}

	t.SignalGroup.GroupID = response.GroupID
	t.SignalGroup.GroupInviteLink = inviteLink

	return nil
}

// UpdateGroup applies the ticker details and the default settings to its group.
func (gc *GroupClient) UpdateGroup(t *storage.Ticker) error {
	if !t.SignalGroup.Connected() {
		return errors.New("signal group not connected")
	}

	params := gc.groupParams(t)
	params["group-id"] = t.SignalGroup.GroupID

	var response any
	return gc.client.CallFor(context.Background(), &response, "updateGroup", &params)
}

func (gc *GroupClient) groupParams(t *storage.Ticker) map[string]any {
	return map[string]any{
		"account":                   gc.settings.Account,
		"name":                      t.Title,
		"description":               t.Description,
		"avatar":                    gc.settings.Avatar,
		"link":                      "enabled",
		"setPermissionAddMember":    "every-member",
		"setPermissionEditDetails":  "only-admins",
		"setPermissionSendMessages": "only-admins",
		"expiration":                86400,
	}
}

func (gc *GroupClient) getInviteLink(groupID string) (string, error) {
	g, err := gc.getGroup(groupID)
	if err != nil {
		return "", err
	}
	if g.GroupInviteLink == "" {
		return "", errors.New("unable to get group invite link")
	}

	return g.GroupInviteLink, nil
}

func (gc *GroupClient) QuitGroup(groupID string) error {
	params := struct {
		Account string `json:"account"`
		GroupID string `json:"group-id"`
		Delete  bool   `json:"delete"`
	}{
		Account: gc.settings.Account,
		GroupID: groupID,
		Delete:  true,
	}

	var response interface{}
	err := gc.client.CallFor(context.Background(), &response, "quitGroup", &params)
	if err != nil {
		return err
	}

	return nil
}

// EndGroup terminates the group for all members. Signal rejects any further
// change to a terminated group, so it can't be left afterwards. signal-cli
// before 0.14.8 lacks terminateGroup, so all members are removed instead.
func (gc *GroupClient) EndGroup(groupID string) error {
	err := gc.terminateGroup(groupID)
	if isMethodNotFound(err) {
		err = gc.removeMembersAndQuit(groupID)
	}
	// The group may already be gone, e.g. by a previous delete attempt
	if isGroupGone(err) {
		return nil
	}
	return err
}

func (gc *GroupClient) removeMembersAndQuit(groupID string) error {
	err := gc.RemoveAllMembers(groupID)
	if err != nil {
		return err
	}
	return gc.QuitGroup(groupID)
}

// isGroupGone reports whether signal-cli rejected a call because the group is
// terminated, unknown to the account or the account is no longer a member.
func isGroupGone(err error) bool {
	var rpcErr *jsonrpc.RPCError
	if !errors.As(err, &rpcErr) {
		return false
	}

	return strings.Contains(rpcErr.Message, "GroupTerminatedException") ||
		strings.Contains(rpcErr.Message, "Group not found") ||
		strings.Contains(rpcErr.Message, "User is not a member in group")
}

func (gc *GroupClient) terminateGroup(groupID string) error {
	params := struct {
		Account string `json:"account"`
		GroupID string `json:"group-id"`
	}{
		Account: gc.settings.Account,
		GroupID: groupID,
	}

	var response any
	return gc.client.CallFor(context.Background(), &response, "terminateGroup", &params)
}

func isMethodNotFound(err error) bool {
	var rpcErr *jsonrpc.RPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == -32601
}

func (gc *GroupClient) ListGroups() ([]ListGroupsResponseGroup, error) {
	ctx := context.Background()

	params := struct {
		Account  string `json:"account"`
		Detailed bool   `json:"detailed"`
	}{
		Account:  gc.settings.Account,
		Detailed: true,
	}

	var response []ListGroupsResponseGroup
	err := gc.client.CallFor(ctx, &response, "listGroups", &params)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func (gc *GroupClient) getGroup(groupID string) (ListGroupsResponseGroup, error) {
	gl, err := gc.ListGroups()
	if err != nil {
		return ListGroupsResponseGroup{}, err
	}

	for _, g := range gl {
		if g.GroupID == groupID {
			return g, nil
		}
	}

	return ListGroupsResponseGroup{}, nil
}

// recipientIdentifier maps user input to a signal-cli recipient:
// phone numbers and UUIDs pass through, anything else is treated as a username.
func recipientIdentifier(input string) string {
	input = strings.TrimSpace(input)
	if input == "" || strings.HasPrefix(input, "+") || unicode.IsDigit(rune(input[0])) ||
		strings.HasPrefix(input, "u:") || uuid.Validate(input) == nil {
		return input
	}
	return "u:" + strings.TrimPrefix(input, "@")
}

func (gc *GroupClient) AddAdminMember(groupId string, number string) error {
	numbers := []string{recipientIdentifier(number)}

	params := struct {
		Account string   `json:"account"`
		GroupID string   `json:"group-id"`
		Member  []string `json:"member"`
		Admin   []string `json:"admin"`
	}{
		Account: gc.settings.Account,
		GroupID: groupId,
		Member:  numbers,
		Admin:   numbers,
	}

	var response interface{}
	err := gc.client.CallFor(context.Background(), &response, "updateGroup", &params)
	if err != nil {
		return err
	}

	return nil
}

func (gc *GroupClient) RemoveAllMembers(groupId string) error {
	g, err := gc.getGroup(groupId)
	if err != nil {
		return err
	}

	recipients := make([]string, 0, len(g.Members))
	for _, m := range g.Members {
		// Exclude the account itself
		if m.Number == gc.settings.Account {
			continue
		}
		// Members with a private number are only known by UUID
		if m.Uuid != "" {
			recipients = append(recipients, m.Uuid)
			continue
		}
		if m.Number != "" {
			recipients = append(recipients, m.Number)
		}
	}

	if len(recipients) == 0 {
		return nil
	}

	return gc.removeMembers(groupId, recipients)
}

func (gc *GroupClient) removeMembers(groupId string, numbers []string) error {
	params := struct {
		Account      string   `json:"account"`
		GroupID      string   `json:"group-id"`
		RemoveMember []string `json:"remove-member"`
	}{
		Account:      gc.settings.Account,
		GroupID:      groupId,
		RemoveMember: numbers,
	}

	var response interface{}
	err := gc.client.CallFor(context.Background(), &response, "updateGroup", &params)
	if err != nil {
		return err
	}

	return nil
}

func ClientFromSettings(settings storage.SignalGroupSettings) jsonrpc.RPCClient {
	return jsonrpc.NewClientWithOpts(settings.ApiUrl, &jsonrpc.RPCClientOpts{
		HTTPClient: &http.Client{Timeout: requestTimeout},
	})
}
