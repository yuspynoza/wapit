package gowa

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wapit/internal/simulator"
	"wapit/internal/store"
)

var (
	errGroupNotFound = &apiError{http.StatusNotFound, "NOT_FOUND", "group not found"}
	groupUserPattern = regexp.MustCompile(`^[0-9]+(-[0-9]+)?$`)
)

func (s *Server) readyDevice(c *call, r *http.Request) (store.Device, error) {
	device, err := s.selectDevice(r)
	c.deviceID = device.ID
	if err != nil {
		return store.Device{}, err
	}
	if !device.Paired() {
		return store.Device{}, errNotLoggedIn
	}

	return device, nil
}

func pageQuery(r *http.Request) (limit, offset int, err error) {
	for name, value := range map[string]*int{"limit": &limit, "offset": &offset} {
		if raw := r.URL.Query().Get(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 || (name == "limit" && n > 100) {
				return 0, 0, invalid("%s: invalid value", name)
			}
			*value = n
		}
	}

	return limit, offset, nil
}

func boolQuery(r *http.Request, name string) (bool, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, invalid("%s: invalid value", name)
	}

	return v, nil
}

func asGroupNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return errGroupNotFound
	}

	return err
}

func normalizeGroupID(raw string) (string, error) {
	value := strings.TrimPrefix(strings.TrimSpace(raw), "+")
	if value == "" {
		return "", invalid("group_id: cannot be blank.")
	}
	name, server, hasServer := strings.Cut(value, "@")
	if hasServer && server != "g.us" {
		return "", &apiError{http.StatusBadRequest, "INVALID_GROUP_ID", "invalid group id"}
	}
	if !groupUserPattern.MatchString(name) {
		return "", &apiError{http.StatusBadRequest, "INVALID_GROUP_ID", "invalid group id"}
	}

	return name + "@g.us", nil
}

func normalizeParticipants(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, invalid("participants: cannot be blank.")
	}
	jids := make([]string, 0, len(raw))
	for _, entry := range raw {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, invalid("participants: cannot be blank.")
		}
		jid, err := chatJID(entry)
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(jid, "@s.whatsapp.net") {
			return nil, &apiError{http.StatusBadRequest, "INVALID_JID", "user is not registered"}
		}
		if !slices.Contains(jids, jid) {
			jids = append(jids, jid)
		}
	}

	return jids, nil
}

func extractInviteCode(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", invalid("link: cannot be blank.")
	}
	if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" {
			return "", invalid("link: must be a valid invite link.")
		}
		code := strings.Trim(parsed.Path, "/")
		if code == "" || strings.Contains(code, "/") {
			return "", invalid("link: must be a valid invite link.")
		}

		return code, nil
	}
	if _, after, ok := strings.Cut(value, "chat.whatsapp.com/"); ok {
		code := strings.Trim(after, "/")
		if code == "" || strings.Contains(code, "/") {
			return "", invalid("link: must be a valid invite link.")
		}

		return code, nil
	}
	if strings.ContainsAny(value, " /\t\r\n") {
		return "", invalid("link: must be a valid invite link.")
	}

	return value, nil
}

// decodeGroupPayload reads either a JSON body or a form-encoded body into a JSON-tagged struct.
func decodeGroupPayload(c *call, r *http.Request, into any) error {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch mediaType {
	case "multipart/form-data":
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return errInvalidBody
		}
		defer func() { _ = r.MultipartForm.RemoveAll() }()
		return decodeValues(c, r.MultipartForm.Value, into)
	case "application/x-www-form-urlencoded":
		if err := r.ParseForm(); err != nil {
			return errInvalidBody
		}
		return decodeValues(c, r.PostForm, into)
	default:
		return decode(r, into)
	}
}

func decodeValues(c *call, values map[string][]string, into any) error {
	payload := map[string]any{}
	for name, list := range values {
		if name == "participants" {
			payload[name] = list
			continue
		}
		if len(list) > 0 {
			payload[name] = list[0]
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return errInvalidBody
	}
	if c.body == "" {
		c.body = string(raw)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return errInvalidBody
	}

	return nil
}

type gowaParticipant struct {
	JID          string `json:"jid"`
	PhoneNumber  string `json:"phone_number"`
	DisplayName  string `json:"display_name,omitempty"`
	IsAdmin      bool   `json:"is_admin"`
	IsSuperAdmin bool   `json:"is_super_admin"`
}

func toGowaParticipant(p store.GroupParticipant, withName bool) gowaParticipant {
	phone, _, _ := strings.Cut(p.JID, "@")
	row := gowaParticipant{
		JID:          p.JID,
		PhoneNumber:  phone,
		IsAdmin:      p.IsAdmin || p.IsSuperAdmin,
		IsSuperAdmin: p.IsSuperAdmin,
	}
	if withName {
		row.DisplayName = p.DisplayName
	}

	return row
}

type gowaGroupSummary struct {
	JID              string            `json:"jid"`
	Name             string            `json:"name"`
	ParticipantCount int               `json:"participant_count"`
	CreatedAt        time.Time         `json:"created_at"`
	Participants     []gowaParticipant `json:"participants,omitzero"`
}

func (s *Server) myGroups(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	limit, offset, err := pageQuery(r)
	if err != nil {
		return nil, err
	}
	includeParticipants, err := boolQuery(r, "participants")
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search")))

	groups, err := s.store.Groups(r.Context(), device.ID)
	if err != nil {
		return nil, err
	}

	filtered := make([]store.Group, 0, len(groups))
	for _, g := range groups {
		if search != "" && !strings.Contains(strings.ToLower(g.Name), search) && !strings.Contains(strings.ToLower(g.JID), search) {
			continue
		}
		filtered = append(filtered, g)
	}
	slices.SortFunc(filtered, func(a, b store.Group) int {
		if order := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); order != 0 {
			return order
		}

		return cmp.Compare(a.JID, b.JID)
	})

	total := len(filtered)
	page := filtered[min(offset, total):]
	if limit > 0 {
		page = page[:min(limit, len(page))]
	}
	data := make([]gowaGroupSummary, len(page))
	for i, g := range page {
		summary := gowaGroupSummary{
			JID:              g.JID,
			Name:             g.Name,
			ParticipantCount: len(g.Participants),
			CreatedAt:        g.CreatedAt,
		}
		if includeParticipants {
			members := make([]gowaParticipant, len(g.Participants))
			for j, p := range g.Participants {
				members[j] = toGowaParticipant(p, false)
			}
			summary.Participants = members
		}
		data[i] = summary
	}

	return &response{"Success get list groups", map[string]any{
		"data":       data,
		"pagination": map[string]int{"limit": limit, "offset": offset, "total": total},
	}}, nil
}

func (s *Server) createGroup(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	var input struct {
		Title        string   `json:"title"`
		Participants []string `json:"participants"`
	}
	if err := decodeGroupPayload(c, r, &input); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return nil, invalid("title: cannot be blank.")
	}
	if utf8.RuneCountInString(title) > 100 {
		return nil, invalid("title: the length must be no more than 100.")
	}
	memberJIDs, err := normalizeParticipants(input.Participants)
	if err != nil {
		return nil, err
	}

	participants := make([]store.GroupParticipant, 0, len(memberJIDs)+1)
	participants = append(participants, store.GroupParticipant{
		JID:          device.JID(),
		DisplayName:  "Wapit " + device.Phone,
		IsAdmin:      true,
		IsSuperAdmin: true,
	})
	for _, jid := range memberJIDs {
		if jid == device.JID() {
			continue
		}
		participants = append(participants, store.GroupParticipant{JID: jid})
	}

	created, err := s.store.CreateGroup(r.Context(), store.Group{
		DeviceID:     device.ID,
		JID:          simulator.NewGroupJID(),
		Name:         title,
		OwnerJID:     device.JID(),
		InviteCode:   simulator.NewInviteCode(),
		Participants: participants,
	})
	if err != nil {
		return nil, err
	}

	return &response{
		fmt.Sprintf("Success created group with id %s", created.JID),
		map[string]string{"group_id": created.JID},
	}, nil
}

func (s *Server) groupInfo(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	groupID, err := normalizeGroupID(r.URL.Query().Get("group_id"))
	if err != nil {
		return nil, err
	}
	g, err := s.store.Group(r.Context(), device.ID, groupID)
	if err != nil {
		return nil, asGroupNotFound(err)
	}

	admins := 0
	for _, p := range g.Participants {
		if p.IsAdmin || p.IsSuperAdmin {
			admins++
		}
	}

	return &response{"Success get group info", map[string]any{
		"jid":                       g.JID,
		"name":                      g.Name,
		"name_set_at":               g.NameSetAt,
		"topic":                     g.Topic,
		"topic_set_at":              g.TopicSetAt,
		"topic_deleted":             g.Topic == "" && !g.TopicSetAt.IsZero(),
		"owner_jid":                 g.OwnerJID,
		"owner_pn":                  g.OwnerJID,
		"created_at":                g.CreatedAt,
		"participant_count":         len(g.Participants),
		"admin_count":               admins,
		"is_locked":                 false,
		"is_announce":               false,
		"is_ephemeral":              false,
		"disappearing_timer":        0,
		"is_incognito":              false,
		"is_join_approval_required": false,
		"member_add_mode":           "admin_add",
		"addressing_mode":           "pn",
		"is_parent":                 false,
		"is_default_sub_group":      false,
		"is_suspended":              false,
	}}, nil
}

func (s *Server) groupParticipants(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	rawID := strings.TrimSpace(r.URL.Query().Get("group_id"))
	if rawID == "" {
		return nil, &apiError{http.StatusBadRequest, "INVALID_GROUP_ID", "Group ID cannot be empty"}
	}
	groupID, err := normalizeGroupID(rawID)
	if err != nil {
		return nil, err
	}
	limit, offset, err := pageQuery(r)
	if err != nil {
		return nil, err
	}
	g, err := s.store.Group(r.Context(), device.ID, groupID)
	if err != nil {
		return nil, asGroupNotFound(err)
	}

	members := slices.Clone(g.Participants)
	slices.SortFunc(members, func(a, b store.GroupParticipant) int { return cmp.Compare(a.JID, b.JID) })

	total := len(members)
	page := members[min(offset, total):]
	if limit > 0 {
		page = page[:min(limit, len(page))]
	}
	rows := make([]gowaParticipant, len(page))
	for i, p := range page {
		rows[i] = toGowaParticipant(p, true)
	}

	return &response{"Success getting group participants", map[string]any{
		"group_id":   g.JID,
		"name":       g.Name,
		"data":       rows,
		"pagination": map[string]int{"limit": limit, "offset": offset, "total": total},
	}}, nil
}

type participantStatus struct {
	Participant string `json:"participant"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

func (s *Server) manageParticipants(action, webhookAction, successMessage string) handlerFunc {
	return func(c *call, r *http.Request) (*response, error) {
		device, err := s.readyDevice(c, r)
		if err != nil {
			return nil, err
		}
		var input struct {
			GroupID      string   `json:"group_id"`
			Participants []string `json:"participants"`
		}
		if err := decodeGroupPayload(c, r, &input); err != nil {
			return nil, err
		}
		groupID, err := normalizeGroupID(input.GroupID)
		if err != nil {
			return nil, err
		}
		jids, err := normalizeParticipants(input.Participants)
		if err != nil {
			return nil, err
		}

		var succeeded, webhookJIDs []string
		errCode := 404
		switch action {
		case "add":
			errCode = 409
			entries := make([]store.GroupParticipant, len(jids))
			for i, jid := range jids {
				entries[i] = store.GroupParticipant{JID: jid}
			}
			succeeded, err = s.store.AddGroupParticipants(r.Context(), device.ID, groupID, entries)
			webhookJIDs = succeeded
		case "remove":
			succeeded, err = s.store.RemoveGroupParticipants(r.Context(), device.ID, groupID, jids)
			webhookJIDs = succeeded
		case "promote":
			succeeded, webhookJIDs, err = s.store.SetGroupParticipantsAdmin(r.Context(), device.ID, groupID, jids, true)
		case "demote":
			succeeded, webhookJIDs, err = s.store.SetGroupParticipantsAdmin(r.Context(), device.ID, groupID, jids, false)
		}
		if err != nil {
			return nil, asGroupNotFound(err)
		}

		if len(webhookJIDs) > 0 {
			if err := s.simulator.GroupParticipants(r.Context(), device, groupID, webhookAction, webhookJIDs); err != nil {
				return nil, err
			}
		}

		results := make([]participantStatus, len(jids))
		for i, jid := range jids {
			if slices.Contains(succeeded, jid) {
				results[i] = participantStatus{
					Participant: jid,
					Status:      "success",
					Message:     fmt.Sprintf("Action %s success", action),
				}
			} else {
				results[i] = participantStatus{
					Participant: jid,
					Status:      "error",
					Message:     fmt.Sprintf("Action %s failed (code %d)", action, errCode),
				}
			}
		}

		return &response{successMessage, results}, nil
	}
}

func (s *Server) setGroupName(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	var input struct {
		GroupID string `json:"group_id"`
		Name    string `json:"name"`
	}
	if err := decodeGroupPayload(c, r, &input); err != nil {
		return nil, err
	}
	groupID, err := normalizeGroupID(input.GroupID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, invalid("name: cannot be blank.")
	}
	if utf8.RuneCountInString(name) > 100 {
		return nil, invalid("name: the length must be between 1 and 100.")
	}
	if err := s.store.UpdateGroupName(r.Context(), device.ID, groupID, name); err != nil {
		return nil, asGroupNotFound(err)
	}

	return &response{fmt.Sprintf("Success update group name to '%s'", name), nil}, nil
}

func (s *Server) setGroupTopic(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	var input struct {
		GroupID string `json:"group_id"`
		Topic   string `json:"topic"`
	}
	if err := decodeGroupPayload(c, r, &input); err != nil {
		return nil, err
	}
	groupID, err := normalizeGroupID(input.GroupID)
	if err != nil {
		return nil, err
	}
	if err := s.store.UpdateGroupTopic(r.Context(), device.ID, groupID, input.Topic); err != nil {
		return nil, asGroupNotFound(err)
	}
	message := "Success update group topic"
	if input.Topic == "" {
		message = "Success remove group topic"
	}

	return &response{message, nil}, nil
}

func (s *Server) leaveGroup(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	var input struct {
		GroupID string `json:"group_id"`
	}
	if err := decodeGroupPayload(c, r, &input); err != nil {
		return nil, err
	}
	groupID, err := normalizeGroupID(input.GroupID)
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteGroup(r.Context(), device.ID, groupID); err != nil {
		return nil, asGroupNotFound(err)
	}

	return &response{"Success leave group", nil}, nil
}

func (s *Server) groupInviteLink(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	groupID, err := normalizeGroupID(r.URL.Query().Get("group_id"))
	if err != nil {
		return nil, err
	}
	reset, err := boolQuery(r, "reset")
	if err != nil {
		return nil, err
	}
	g, err := s.store.Group(r.Context(), device.ID, groupID)
	if err != nil {
		return nil, asGroupNotFound(err)
	}
	code := g.InviteCode
	if reset || code == "" {
		code = simulator.NewInviteCode()
		if err := s.store.SetGroupInviteCode(r.Context(), device.ID, groupID, code); err != nil {
			return nil, asGroupNotFound(err)
		}
	}

	return &response{"Success get group invite link", map[string]string{
		"invite_link": simulator.InviteLink(code),
		"group_id":    g.JID,
	}}, nil
}

func (s *Server) joinGroupWithLink(c *call, r *http.Request) (*response, error) {
	device, err := s.readyDevice(c, r)
	if err != nil {
		return nil, err
	}
	var input struct {
		Link string `json:"link"`
	}
	if err := decodeGroupPayload(c, r, &input); err != nil {
		return nil, err
	}
	code, err := extractInviteCode(input.Link)
	if err != nil {
		return nil, err
	}

	source, err := s.store.GroupByInviteCode(r.Context(), code)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err == nil {
		if existing, lookupErr := s.store.Group(r.Context(), device.ID, source.JID); lookupErr == nil {
			return &response{"Success joined group", map[string]string{"group_id": existing.JID}}, nil
		}
		participants := slices.Clone(source.Participants)
		if !slices.ContainsFunc(participants, func(p store.GroupParticipant) bool { return p.JID == device.JID() }) {
			participants = append(participants, store.GroupParticipant{
				JID:         device.JID(),
				DisplayName: "Wapit " + device.Phone,
			})
		}
		joined, err := s.store.CreateGroup(r.Context(), store.Group{
			DeviceID:     device.ID,
			JID:          source.JID,
			Name:         source.Name,
			NameSetAt:    source.NameSetAt,
			Topic:        source.Topic,
			TopicSetAt:   source.TopicSetAt,
			OwnerJID:     source.OwnerJID,
			InviteCode:   source.InviteCode,
			CreatedAt:    source.CreatedAt,
			Participants: participants,
		})
		if err != nil {
			return nil, err
		}

		return &response{"Success joined group", map[string]string{"group_id": joined.JID}}, nil
	}

	joined, err := s.store.CreateGroup(r.Context(), store.Group{
		DeviceID:   device.ID,
		JID:        simulator.NewGroupJID(),
		Name:       "Grup " + code[:min(6, len(code))],
		OwnerJID:   device.JID(),
		InviteCode: code,
		Participants: []store.GroupParticipant{
			{JID: device.JID(), DisplayName: "Wapit " + device.Phone},
		},
	})
	if err != nil {
		return nil, err
	}

	return &response{"Success joined group", map[string]string{"group_id": joined.JID}}, nil
}
