package ingest

import (
	"encoding/json"

	"github.com/donaldgifford/lore/internal/store"
)

// Events and actions that change who can see what.
const (
	eventAuthorization = "github_app_authorization"
	eventMember        = "member"
	eventMembership    = "membership"
	eventTeamAdd       = "team_add"
	eventOrganization  = "organization"

	actionRevoked         = "revoked"
	actionRemoved         = "removed"
	actionAdded           = "added"
	actionAddedToRepo     = "added_to_repository"
	actionRemovedFromRepo = "removed_from_repository"
	actionPrivatized      = "privatized"
	actionTransferred     = "transferred"
	actionMemberRemoved   = "member_removed"
)

// accessPayload is the parts of a payload that say whose access changed.
type accessPayload struct {
	Member     *idOnly `json:"member"`
	Membership *struct {
		User *idOnly `json:"user"`
	} `json:"membership"`
	Changes *struct {
		Repository json.RawMessage `json:"repository"`
	} `json:"changes"`
	RepositoriesRemoved []idOnly `json:"repositories_removed"`
}

type idOnly struct {
	ID int64 `json:"id"`
}

// access works out what a delivery does to what people may see
// (ADR-0004). It runs for every delivery, in scope or not: a role on a
// repository lore does not ingest still decides nothing, but a wrong
// "nothing changed" would leave someone seeing what they no longer may.
//
// Only one direction can leak: a stored listing that outlives the access
// it records. Where the payload names who lost access, they are marked;
// where it names a repository, everyone holding a row for it is. Access
// gained is not something lore can work out without GitHub's permission
// model, so the honest mark is the named person, or everyone.
func (d *delivery) access() store.AccessEffect {
	var p accessPayload
	// A payload that does not decode is reported by its handler. Here
	// it changes nothing.
	if err := json.Unmarshal(d.body, &p); err != nil {
		return store.AccessEffect{}
	}
	var e store.AccessEffect
	action := d.env.Action
	switch d.meta.Event {
	case eventAuthorization:
		if action == actionRevoked && d.env.Sender != nil {
			e.Revoke = one(d.env.Sender.ID)
		}
	case eventMember, eventMembership:
		e.StaleUsers = one(p.Member.id())
	case eventOrganization:
		if action == actionMemberRemoved && p.Membership != nil {
			e.StaleUsers = one(p.Membership.User.id())
		}
	case eventTeamAdd:
		e.StaleAll = true
	case eventTeam:
		everyone, repo := teamAccess(action, &p)
		e.StaleAll = everyone
		if repo {
			e.StaleRepos = one(d.out.RepoID)
		}
	case eventRepository:
		e.StaleAll = action == actionPrivatized || action == actionTransferred
	case eventInstallationRepos:
		e.StaleAll = action == actionAdded
		e.StaleRepos = ids(p.RepositoriesRemoved)
	}
	return e
}

// id is the id a payload gave, or 0 when it gave none.
func (u *idOnly) id() int64 {
	if u == nil {
		return 0
	}
	return u.ID
}

// ids is the ids a payload listed.
func ids(list []idOnly) []int64 {
	if len(list) == 0 {
		return nil
	}
	out := make([]int64, 0, len(list))
	for i := range list {
		out = append(out, list[i].ID)
	}
	return out
}

// one is the list holding id, or nil when a payload left it out.
func one(id int64) []int64 {
	if id == 0 {
		return nil
	}
	return []int64{id}
}

// teamAccess is what a team event does: whether everyone's listing is in
// doubt, or only that of the people holding the repository it names.
func teamAccess(action string, p *accessPayload) (everyone, repo bool) {
	switch action {
	case actionAddedToRepo, actionDeleted:
		return true, false
	case actionRemovedFromRepo:
		return false, true
	case actionEdited:
		return false, p.Changes != nil && len(p.Changes.Repository) > 0
	}
	return false, false
}
