package inbox

import (
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"wapit/internal/simulator"
	"wapit/internal/store"
)

type groupView struct {
	store.Group
	InviteLink string `json:"invite_link"`
}

func toGroupView(g store.Group) groupView {
	return groupView{Group: g, InviteLink: simulator.InviteLink(g.InviteCode)}
}

func (s *Server) groups(r *http.Request) (any, error) {
	groups, err := s.store.Groups(r.Context(), r.URL.Query().Get("device"))
	if err != nil {
		return nil, err
	}
	list := make([]groupView, len(groups))
	for i, g := range groups {
		list[i] = toGroupView(g)
	}

	return list, nil
}

func (s *Server) createGroup(r *http.Request) (any, error) {
	var input struct {
		DeviceID     string `json:"device_id"`
		Name         string `json:"name"`
		Topic        string `json:"topic"`
		Participants []struct {
			Phone       string `json:"phone"`
			DisplayName string `json:"display_name"`
			IsAdmin     bool   `json:"is_admin"`
		} `json:"participants"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	device, err := s.store.Device(r.Context(), input.DeviceID)
	if err != nil {
		return nil, err
	}
	if !device.Paired() {
		return nil, simulator.ErrNotPaired
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, problem("Nama grup harus diisi.")
	}
	if utf8.RuneCountInString(name) > 100 {
		return nil, problem("Nama grup maksimal 100 karakter.")
	}

	participants := []store.GroupParticipant{
		{
			JID:          device.JID(),
			DisplayName:  "Wapit " + device.Phone,
			IsAdmin:      true,
			IsSuperAdmin: true,
		},
	}
	for _, entry := range input.Participants {
		raw := strings.TrimSpace(entry.Phone)
		if raw == "" {
			continue
		}
		raw, _, _ = strings.Cut(raw, "@")
		phone, err := simulator.CleanPhone(raw)
		if err != nil {
			return nil, err
		}
		jid := phone + "@s.whatsapp.net"
		if slices.ContainsFunc(participants, func(p store.GroupParticipant) bool { return p.JID == jid }) {
			continue
		}
		participants = append(participants, store.GroupParticipant{
			JID:         jid,
			DisplayName: strings.TrimSpace(entry.DisplayName),
			IsAdmin:     entry.IsAdmin,
		})
	}

	created, err := s.store.CreateGroup(r.Context(), store.Group{
		DeviceID:     device.ID,
		JID:          simulator.NewGroupJID(),
		Name:         name,
		Topic:        strings.TrimSpace(input.Topic),
		OwnerJID:     device.JID(),
		InviteCode:   simulator.NewInviteCode(),
		Participants: participants,
	})
	if err != nil {
		return nil, err
	}

	return toGroupView(created), nil
}

func (s *Server) updateGroup(r *http.Request) (any, error) {
	deviceID, jid := r.PathValue("device"), r.PathValue("jid")
	var input struct {
		Name  *string `json:"name"`
		Topic *string `json:"topic"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return nil, problem("Nama grup harus diisi.")
		}
		if utf8.RuneCountInString(name) > 100 {
			return nil, problem("Nama grup maksimal 100 karakter.")
		}
		if err := s.store.UpdateGroupName(r.Context(), deviceID, jid, name); err != nil {
			return nil, err
		}
	}
	if input.Topic != nil {
		if err := s.store.UpdateGroupTopic(r.Context(), deviceID, jid, strings.TrimSpace(*input.Topic)); err != nil {
			return nil, err
		}
	}
	updated, err := s.store.Group(r.Context(), deviceID, jid)
	if err != nil {
		return nil, err
	}

	return toGroupView(updated), nil
}

func (s *Server) deleteGroup(r *http.Request) (any, error) {
	deviceID, jid := r.PathValue("device"), r.PathValue("jid")
	device, err := s.store.Device(r.Context(), deviceID)
	if err != nil {
		return nil, err
	}
	if err := s.store.DeleteGroup(r.Context(), deviceID, jid); err != nil {
		return nil, err
	}
	if device.Paired() {
		if err := s.simulator.GroupParticipants(r.Context(), device, jid, "leave", []string{device.JID()}); err != nil {
			return nil, err
		}
	}

	return nil, nil
}

func (s *Server) resetGroupInviteLink(r *http.Request) (any, error) {
	deviceID, jid := r.PathValue("device"), r.PathValue("jid")
	if err := s.store.SetGroupInviteCode(r.Context(), deviceID, jid, simulator.NewInviteCode()); err != nil {
		return nil, err
	}
	updated, err := s.store.Group(r.Context(), deviceID, jid)
	if err != nil {
		return nil, err
	}

	return toGroupView(updated), nil
}

func (s *Server) addGroupParticipant(r *http.Request) (any, error) {
	deviceID, jid := r.PathValue("device"), r.PathValue("jid")
	device, err := s.store.Device(r.Context(), deviceID)
	if err != nil {
		return nil, err
	}
	var input struct {
		Phone       string `json:"phone"`
		DisplayName string `json:"display_name"`
		IsAdmin     bool   `json:"is_admin"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	raw, _, _ := strings.Cut(strings.TrimSpace(input.Phone), "@")
	phone, err := simulator.CleanPhone(raw)
	if err != nil {
		return nil, err
	}
	memberJID := phone + "@s.whatsapp.net"
	added, err := s.store.AddGroupParticipants(r.Context(), deviceID, jid, []store.GroupParticipant{
		{JID: memberJID, DisplayName: strings.TrimSpace(input.DisplayName), IsAdmin: input.IsAdmin},
	})
	if err != nil {
		return nil, err
	}
	if len(added) == 0 {
		return nil, problem("Nomor ini sudah menjadi anggota grup.")
	}
	if err := s.simulator.GroupParticipants(r.Context(), device, jid, "join", added); err != nil {
		return nil, err
	}
	updated, err := s.store.Group(r.Context(), deviceID, jid)
	if err != nil {
		return nil, err
	}

	return toGroupView(updated), nil
}

func (s *Server) updateGroupParticipant(r *http.Request) (any, error) {
	deviceID, jid, member := r.PathValue("device"), r.PathValue("jid"), r.PathValue("member")
	device, err := s.store.Device(r.Context(), deviceID)
	if err != nil {
		return nil, err
	}
	var input struct {
		DisplayName *string `json:"display_name"`
		IsAdmin     *bool   `json:"is_admin"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	if input.DisplayName != nil {
		if err := s.store.UpdateGroupParticipantName(r.Context(), deviceID, jid, member, strings.TrimSpace(*input.DisplayName)); err != nil {
			return nil, err
		}
	}
	if input.IsAdmin != nil {
		matched, updated, err := s.store.SetGroupParticipantsAdmin(r.Context(), deviceID, jid, []string{member}, *input.IsAdmin)
		if err != nil {
			return nil, err
		}
		if len(matched) == 0 {
			return nil, store.ErrNotFound
		}
		if len(updated) > 0 {
			action := "demote"
			if *input.IsAdmin {
				action = "promote"
			}
			if err := s.simulator.GroupParticipants(r.Context(), device, jid, action, updated); err != nil {
				return nil, err
			}
		}
	}
	updatedGroup, err := s.store.Group(r.Context(), deviceID, jid)
	if err != nil {
		return nil, err
	}

	return toGroupView(updatedGroup), nil
}

func (s *Server) removeGroupParticipant(r *http.Request) (any, error) {
	deviceID, jid, member := r.PathValue("device"), r.PathValue("jid"), r.PathValue("member")
	device, err := s.store.Device(r.Context(), deviceID)
	if err != nil {
		return nil, err
	}
	removed, err := s.store.RemoveGroupParticipants(r.Context(), deviceID, jid, []string{member})
	if err != nil {
		return nil, err
	}
	if len(removed) == 0 {
		return nil, store.ErrNotFound
	}
	if err := s.simulator.GroupParticipants(r.Context(), device, jid, "leave", removed); err != nil {
		return nil, err
	}

	return nil, nil
}
