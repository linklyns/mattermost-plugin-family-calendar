package main

// "When works for you?" date polls: the model and how options are ranked.

import (
	"slices"
	"sort"
	"time"
)

const (
	answerYes      = "yes"
	answerIfNeeded = "ifneeded"
	answerNo       = "no"

	pollOpen    = "open"
	pollLocking = "locking" // a lock-in is creating the event
	pollLocked  = "locked"

	maxPollOptions = 10
)

type Poll struct {
	ID           string
	ChannelID    string
	CreatorID    string
	Title        string
	Description  string
	Timezone     string // the creator's, used to show times to everyone
	Deadline     int64  // milliseconds; 0 for none
	MustAttend   []string
	Status       string
	LockedOption string
	Reminded     bool
	ClosedShown  bool   // the cards already say voting has closed
	EventID      string // once locked in
	// Event is set when the cards are redrawn because the event changed.
	Event     *eventState
	CreatedAt int64
	Options   []*PollOption
}

type PollOption struct {
	ID    string
	Start int64 // milliseconds; 0 for an all-day option
	End   int64
	Date  string // YYYY-MM-DD for an all-day option
	Sort  int
	Votes map[string]string // user id to answer
}

// votingClosed is true once the deadline has passed or the creator closed the poll.
func (poll *Poll) votingClosed(now time.Time) bool {
	return poll.Deadline > 0 && now.UnixMilli() >= poll.Deadline
}

func (poll *Poll) option(id string) *PollOption {
	for _, o := range poll.Options {
		if o.ID == id {
			return o
		}
	}
	return nil
}

func (poll *Poll) hasVoted(userID string) bool {
	return slices.ContainsFunc(poll.Options, func(o *PollOption) bool { return o.Votes[userID] != "" })
}

// voters lists who gave an answer, in a stable order.
func (o *PollOption) voters(answer string) []string {
	ids := []string{}
	for id, a := range o.Votes {
		if a == answer {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// score counts a yes as 2 and "if needed" as 1.
func (o *PollOption) score() int {
	return 2*len(o.voters(answerYes)) + len(o.voters(answerIfNeeded))
}

// missing lists the must-attend people who have not said they can make it.
func (poll *Poll) missing(o *PollOption) []string {
	ids := []string{}
	for _, id := range poll.MustAttend {
		if a := o.Votes[id]; a != answerYes && a != answerIfNeeded {
			ids = append(ids, id)
		}
	}
	return ids
}

// ranked orders the options best first. Those missing a must-attend person come after
// all the others; within each group the higher score wins, then the earlier line.
func (poll *Poll) ranked() []*PollOption {
	options := slices.Clone(poll.Options)
	sort.SliceStable(options, func(i, j int) bool {
		a, b := options[i], options[j]
		if am, bm := len(poll.missing(a)) > 0, len(poll.missing(b)) > 0; am != bm {
			return bm
		}
		if a.score() != b.score() {
			return a.score() > b.score()
		}
		return a.Sort < b.Sort
	})
	return options
}

// best returns the ids of the leading option and any tied with it. Nothing leads until
// somebody can make something.
func (poll *Poll) best() map[string]bool {
	best := map[string]bool{}
	ranked := poll.ranked()
	if len(ranked) == 0 || ranked[0].score() == 0 {
		return best
	}
	top := ranked[0]
	for _, o := range ranked {
		if o.score() == top.score() && (len(poll.missing(o)) > 0) == (len(poll.missing(top)) > 0) {
			best[o.ID] = true
		}
	}
	return best
}
