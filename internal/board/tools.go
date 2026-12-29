package board

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Outside is what the tools reach besides the board.
type Outside struct {
	Sessions interface {
		Session(ctx context.Context, id uuid.UUID) (conversation.Session, error)
	}
	Files interface { // nil without a workspace
		ReadFile(name string, limit int64) ([]byte, error)
		WriteFile(name string, content []byte) error
	}
	Web interface {
		Download(ctx context.Context, url string, limit int64) (name string, content []byte, err error)
	}
}

// tool is one of the board. Subagents have none: what they find goes to their parent.
type tool struct {
	def    tools.Definition
	assess func(tools.Call) tools.Assessment
	run    func(context.Context, tools.Call) (any, error)
}

func (t *tool) Definition() tools.Definition { return t.def }

func (t *tool) Available(_ context.Context, p permissions.Principal) bool { return p.Depth == 0 }

func (t *tool) Assess(_ context.Context, c tools.Call) tools.Assessment {
	if t.assess == nil {
		return tools.Assessment{}
	}
	return t.assess(c)
}

func (t *tool) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	out, err := t.run(ctx, c)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.JSON(out), nil
}

func author(c tools.Call) Author {
	return Author{Session: c.Principal.SessionID, Permissions: c.Principal.Permissions}
}

func (s *Service) reader(id, description, properties string, run func(context.Context, tools.Call) (any, error)) *tool {
	return &tool{run: run, def: tools.Definition{ID: id, Effect: permissions.Read, Location: tools.Local, Concurrency: tools.Shared, Idempotent: true,
		Permissions: []string{permissions.BoardRead}, Description: description, Parameters: schema(properties)}}
}

func (s *Service) writer(id, description, properties string, run func(context.Context, tools.Call) (any, error), required ...string) *tool {
	return &tool{run: run, def: tools.Definition{ID: id, Effect: permissions.Internal, Location: tools.Local,
		Permissions: []string{permissions.BoardRead, permissions.BoardWrite}, Description: description, Parameters: schema(properties, required...)}}
}

func schema(properties string, required ...string) string {
	list, _ := json.Marshal(append([]string{}, required...))
	return `{"type":"object","additionalProperties":false,"required":` + string(list) + `,"properties":{` + properties + `}}`
}

const (
	cardProperty  = `"card":{"type":"integer","minimum":1,"description":"Card number; the card you work on when left out"}`
	factsProperty = `"facts":{"type":"object","description":"Structured facts for whoever continues, such as changed_files or decisions"}`
)

// Tools returns the 14 tools of the board.
func (s *Service) Tools(o Outside) []tools.Tool {
	heartbeat := s.action(Heartbeat, "Tell the user how a long piece of work is going. Not needed for short ones.",
		`"text":{"type":"string","maxLength":500}`)
	review := s.action(RequestReview, "Hand your finished and checked card to a reviewer instead of completing it.",
		`"text":{"type":"string","minLength":1,"description":"What was done and how it was checked"},"reviewer":{"type":"string","enum":["user","agent"],"description":"Default is the user; agent is another worker, with a fresh view"},`+factsProperty, "text")
	heartbeat.def.OnRequest, review.def.OnRequest = true, true // only the worker of a card has a use for them
	out := []tools.Tool{
		s.show(), s.list(), s.create(o), heartbeat, review,
		s.action(Complete, "Mark a card as done. Do it only after checking the result.",
			cardProperty+`,"text":{"type":"string","minLength":1,"description":"What was done and how it was checked, for the user and for the cards that wait for this one"},`+factsProperty, "text"),
		s.action(Block, "Stop a card and say why. Only for what you cannot solve yourself.",
			cardProperty+`,"text":{"type":"string","minLength":1,"description":"What is missing, in one or two sentences"},
			"kind":{"type":"string","enum":["dependency","needs_input","capability","transient"],"description":"dependency: waits for its other cards and continues by itself. needs_input: the user must decide. capability: something you cannot do or reach. transient: a failure that may pass"},
			"until":{"type":"string","format":"date-time","description":"Continue by itself at this time"}`, "text"),
		s.action(RequestChanges, "Send a card in review back to work, with what must change.",
			cardProperty+`,"text":{"type":"string","minLength":1,"description":"Exactly what must change"}`, "text"),
		s.unblock(), s.comment(), s.link(), s.attach(o), s.attachURL(o), s.attachments(o),
	}
	return out
}

// action exposes a Verb as a tool.
func (s *Service) action(v Verb, description, properties string, required ...string) *tool {
	return s.writer("board."+string(v), description, properties, func(ctx context.Context, c tools.Call) (any, error) {
		var a struct {
			Action
			Card int `json:"card"`
		}
		if err := c.Bind(&a); err != nil {
			return nil, err
		}
		a.Action.Card, a.Verb = a.Card, v
		card, err := s.Act(ctx, c.Principal.UserID, author(c), a.Action)
		return brief(card), err
	}, required...)
}

// brief is what the model needs to know about a card that just changed.
func brief(c Card) any {
	return map[string]any{"card": c.Number, "title": c.Title, "status": c.Status}
}

func (s *Service) own(ctx context.Context, c tools.Call, number int) (int, error) {
	if number != 0 {
		return number, nil
	}
	err := s.Store.Board(ctx, c.Principal.UserID, func(tx Tx) error {
		card, err := target(ctx, tx, author(c), 0)
		number = card.Number
		return err
	})
	return number, err
}

func (s *Service) show() *tool {
	return s.reader("board.show", "Open a card of the board: what it asks, what it waits for, comments, history and files.", cardProperty,
		func(ctx context.Context, c tools.Call) (any, error) {
			var a struct{ Card int }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			number, err := s.own(ctx, c, a.Card)
			if err != nil {
				return nil, err
			}
			return s.Show(ctx, c.Principal.UserID, number)
		})
}

func (s *Service) list() *tool {
	return s.reader("board.list", "List the cards of the board, the most important first. Archived ones only when asked for by status.",
		`"status":{"type":"string","enum":["triage","todo","scheduled","ready","running","blocked","review","done","archived"]},
		"assignee":{"type":"string","enum":["agent","user"]},"project":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":200,"description":"Default 50"}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			f := Filter{Limit: 50}
			if err := c.Bind(&f); err != nil {
				return nil, err
			}
			cards, err := s.List(ctx, c.Principal.UserID, f)
			if err != nil {
				return nil, err
			}
			for i := range cards {
				cards[i].Body, cards[i].Facts, cards[i].Summary = "", nil, clip(cards[i].Summary, 200)
			}
			return map[string]any{"cards": append([]Card{}, cards...)}, nil
		})
}

func (s *Service) create(o Outside) *tool {
	return s.writer("board.create", "Put work on the board. A card of the agent is done in the background by a worker that knows nothing of this conversation, asks nothing, and cannot do what needs approval: "+
		"write everything it needs. A card of the user is theirs to do. Split work that has independent parts, and use waits_for for what needs the result of another card.",
		`"title":{"type":"string","minLength":1,"maxLength":200},
		"body":{"type":"string","maxLength":20000,"description":"What to do, with facts and paths, and how to tell that it is done"},
		"assignee":{"type":"string","enum":["agent","user"],"description":"Default is agent"},
		"project":{"type":"string","maxLength":100},"priority":{"type":"integer","minimum":-10,"maximum":10,"description":"Higher goes first; default 0"},
		"waits_for":{"type":"array","maxItems":20,"items":{"type":"integer","minimum":1},"description":"Cards that must be over before this one starts"},
		"skills":{"type":"array","maxItems":20,"items":{"type":"string"},"description":"Skills the worker opens first"},
		"start_at":{"type":"string","format":"date-time","description":"Not before this time"},
		"triage":{"type":"boolean","description":"Only write it down; somebody decides later"},
		"idempotency_key":{"type":"string","maxLength":200,"description":"The same key never creates a second card"}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			var r Request
			if err := c.Bind(&r); err != nil {
				return nil, err
			}
			own, err := o.Sessions.Session(ctx, c.Principal.SessionID)
			if err != nil {
				return nil, err
			}
			by := author(c)
			by.Tools = own.Tools
			if r.Key == "" { // a call that is repeated after a crash must not add a second card
				r.Key = "call:" + c.Principal.RunID.String() + ":" + c.ID
			}
			card, err := s.Create(ctx, c.Principal.UserID, by, r)
			return brief(card), err
		}, "title")
}

func (s *Service) unblock() *tool {
	return s.writer("board.unblock", "Put a blocked, waiting or finished card back to work, when what stopped it is solved.",
		`"card":{"type":"integer","minimum":1},"text":{"type":"string","description":"What changed, for the worker"}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			var a struct {
				Card int
				Text string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			card, err := s.Act(ctx, c.Principal.UserID, author(c), Action{Verb: Reopen, Card: a.Card, Text: a.Text})
			return brief(card), err
		}, "card")
}

func (s *Service) comment() *tool {
	return s.writer("board.comment", "Leave a lasting note on a card, for the user and for later workers.",
		cardProperty+`,"text":{"type":"string","minLength":1,"maxLength":20000}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			var a struct {
				Card int
				Text string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			number, err := s.own(ctx, c, a.Card)
			if err != nil {
				return nil, err
			}
			return map[string]any{"card": number}, s.Comment(ctx, c.Principal.UserID, author(c), number, a.Text)
		}, "text")
}

func (s *Service) link() *tool {
	return s.writer("board.link", "Make a card wait for another one, or stop waiting for it.",
		`"card":{"type":"integer","minimum":1,"description":"The one that waits"},"waits_for":{"type":"integer","minimum":1},"remove":{"type":"boolean"}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			var a struct {
				Card     int
				WaitsFor int `json:"waits_for"`
				Remove   bool
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			card, err := s.Relate(ctx, c.Principal.UserID, author(c), Link{a.WaitsFor, a.Card}, !a.Remove)
			return brief(card), err
		}, "card", "waits_for")
}

func (s *Service) attach(o Outside) *tool {
	return s.writer("board.attach", "Attach a file to a card: a path of the workspace, or the content of a new text file.",
		cardProperty+`,"path":{"type":"string","description":"File of the workspace"},"name":{"type":"string","maxLength":200,"description":"Name on the card; needed with content"},"content":{"type":"string"}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			var a struct {
				Card                int
				Path, Name, Content string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			f := File{Name: a.Name, Content: []byte(a.Content)}
			if (a.Path == "") == (a.Content == "") {
				return nil, tools.Failf(tools.KindInvalidArguments, "give either a path or a content")
			}
			if a.Path != "" {
				if o.Files == nil || !slices.Contains(c.Principal.Permissions, permissions.FSRead) {
					return nil, tools.Failf(tools.KindDenied, "this session cannot read files")
				}
				var err error
				if f.Content, err = o.Files.ReadFile(a.Path, MaxFile); err != nil {
					return nil, err
				}
				if f.Name == "" {
					f.Name = path.Base(a.Path)
				}
			}
			return s.attachTo(ctx, c, a.Card, f)
		})
}

func (s *Service) attachTo(ctx context.Context, c tools.Call, number int, f File) (any, error) {
	number, err := s.own(ctx, c, number)
	if err != nil {
		return nil, err
	}
	f.Card = number
	if f, err = s.Attach(ctx, c.Principal.UserID, author(c), f); err != nil {
		return nil, err
	}
	return map[string]any{"card": number, "file": f.ID, "name": f.Name, "size": f.Size}, nil
}

func (s *Service) attachURL(o Outside) *tool {
	t := s.writer("board.attach_url", "Download a public URL and attach the file to a card, up to 10 MB.",
		cardProperty+`,"url":{"type":"string","minLength":1,"maxLength":4000},"name":{"type":"string","maxLength":200}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			var a struct {
				Card      int
				URL, Name string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			name, content, err := o.Web.Download(ctx, a.URL, MaxFile)
			if err != nil {
				return nil, err
			}
			if a.Name != "" {
				name = a.Name
			}
			return s.attachTo(ctx, c, a.Card, File{Name: name, Content: content, Source: a.URL})
		}, "url")
	t.def.Permissions = append(t.def.Permissions, permissions.NetFetch)
	return t
}

func (s *Service) attachments(o Outside) *tool {
	type args struct {
		Card   int
		File   int64
		SaveTo string `json:"save_to"`
	}
	t := s.reader("board.attachments", "List the files of a card, read one as text, or save one to the workspace.",
		cardProperty+`,"file":{"type":"integer","description":"Number of the file to read or save"},"save_to":{"type":"string","description":"Path in the workspace"}`,
		func(ctx context.Context, c tools.Call) (any, error) {
			var a args
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			number, err := s.own(ctx, c, a.Card)
			if err != nil {
				return nil, err
			}
			if a.File == 0 {
				d, err := s.Show(ctx, c.Principal.UserID, number)
				return map[string]any{"card": number, "files": append([]File{}, d.Files...)}, err
			}
			f, err := s.Store.CardFile(ctx, c.Principal.UserID, number, a.File)
			if err != nil {
				return nil, err
			}
			switch {
			case a.SaveTo != "" && (o.Files == nil || !slices.Contains(c.Principal.Permissions, permissions.FSWrite)):
				return nil, tools.Failf(tools.KindDenied, "this session cannot write files")
			case a.SaveTo != "":
				return map[string]any{"saved": a.SaveTo, "size": f.Size}, o.Files.WriteFile(a.SaveTo, f.Content)
			case !utf8.Valid(f.Content):
				return nil, tools.Failf(tools.KindInvalidArguments, "%s is not text; save it to the workspace to use it", f.Name)
			}
			return map[string]any{"name": f.Name, "content": string(f.Content)}, nil
		})
	// Saving writes to the workspace, so it follows the same rule as writing a file.
	t.def.Effect, t.def.Untrusted, t.def.Concurrency = permissions.Write, true, tools.Exclusive
	t.assess = func(c tools.Call) tools.Assessment {
		var a args
		_ = c.Bind(&a) // validated before
		return tools.Assessment{ReadOnly: a.SaveTo == "", Reason: "save a file of card " + itoa(a.Card) + " to the workspace"}
	}
	return t
}
