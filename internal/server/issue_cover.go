package server

import "github.com/parithosh/piecesoflife/internal/store"

// IssuePerson is a member as shown on an issue's cover.
type IssuePerson struct {
	ID        int64
	Name      string
	AvatarURL *string
}

// IssueContentsRow is one page of the issue in the cover's contents list,
// with the members who are on it.
type IssueContentsRow struct {
	Title  string
	People []IssuePerson
}

// issueCover collects what a published issue's cover shows from its loaded
// pages: every contributor in reading order, and a contents row per page.
func issueCover(d *IssuePageData) (people []IssuePerson, rows []IssueContentsRow) {
	rows = make([]IssueContentsRow, d.PageCount)
	seen := make(map[int64]bool, 8)
	onPage := make([]map[int64]bool, d.PageCount)
	pageOf := make(map[int64]int, len(d.Questions)+len(d.DirectedQuestions))

	for i, q := range d.Questions {
		rows[i].Title = q.Text
		pageOf[q.ID] = i
	}
	if d.DiaryIdx >= 0 {
		rows[d.DiaryIdx].Title = "From the notebooks"
	}
	if d.DirectedIdx >= 0 {
		rows[d.DirectedIdx].Title = "The hot seat"
		for _, q := range d.DirectedQuestions {
			pageOf[q.ID] = d.DirectedIdx
		}
	}
	if d.DumpIdx >= 0 {
		rows[d.DumpIdx].Title = "The photo & video dump"
	}

	add := func(page int, userID int64, p IssuePerson) {
		if onPage[page] == nil {
			onPage[page] = make(map[int64]bool, 8)
		}
		if !onPage[page][userID] {
			onPage[page][userID] = true
			rows[page].People = append(rows[page].People, p)
		}
		if !seen[userID] {
			seen[userID] = true
			people = append(people, p)
		}
	}
	for i := range d.Responses {
		r := &d.Responses[i]
		page, ok := pageOf[r.Response.QuestionID]
		if !ok || !store.HasAnswerContent(r.Blocks) {
			continue
		}
		add(page, r.User.ID, IssuePerson{ID: r.User.ID, Name: r.User.Name, AvatarURL: r.User.AvatarURL})
	}
	for _, g := range d.DiaryGroups {
		add(d.DiaryIdx, g.UserID, IssuePerson{ID: g.UserID, Name: g.UserName, AvatarURL: g.UserAvatarURL})
	}
	for _, g := range d.DumpGroups {
		add(d.DumpIdx, g.UserID, IssuePerson{ID: g.UserID, Name: g.UserName, AvatarURL: g.UserAvatarURL})
	}

	return people, rows
}
