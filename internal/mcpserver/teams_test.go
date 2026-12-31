package mcpserver_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/mcpserver"
	"github.com/flexdinesh/arto/internal/posts"
	"github.com/flexdinesh/arto/internal/testkit"
)

type teamItem struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	Mine   bool   `json:"mine"`
}

type teamList struct {
	Items []teamItem `json:"items"`
	Total int        `json:"total"`
}

type teamPersonas struct {
	Team *struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"team"`
}

// memAs connects an in-memory client to the hosted tools acting for owner
// in team. opts.Posts defaults to the env's.
func memAs(t *testing.T, kit *testkit.Env, opts mcpserver.Options, owner, team string) fixture {
	t.Helper()
	if opts.Posts == nil {
		opts.Posts = kit.Posts
	}
	opts.Media = kit.Media
	opts.BaseURL = baseURL + "/"
	opts.Version = "test"
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := mcpserver.NewServerAsIn(opts, owner, team).Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return fixture{cs: cs, posts: opts.Posts, user: owner, actor: posts.Actor{UserID: owner, TeamID: team}}
}

// Discovery agrees with the active capability: with teams off the schemas,
// instructions and guide are the fixture's contract; with teams on,
// list_personas adds the connection's team and visibility describes team.
func TestTeamsToolContract(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, kit *testkit.Env) {
		ctx := context.Background()
		contract := readAgentContract(t)
		teamFields := map[string][]string{"list_personas": {"team", "team.slug", "team.name"}}
		decode := func(v any) toolSchema {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var s toolSchema
			if err := json.Unmarshal(raw, &s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		for _, mode := range []struct {
			name  string
			opts  mcpserver.Options
			teams bool
		}{
			{"off", mcpserver.Options{}, false},
			{"on", mcpserver.Options{Teams: kit.Identity}, true},
		} {
			f := memFixture(t, kit, mode.opts)
			res, err := f.cs.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			var visibility []string
			for _, tool := range res.Tools {
				want, ok := contract.Tools[tool.Name]
				if !ok {
					continue
				}
				out := decode(tool.OutputSchema)
				wantOut := want.Output
				if mode.teams {
					wantOut = append(slices.Clone(wantOut), teamFields[tool.Name]...)
				}
				if got := slices.Sorted(slices.Values(out.fields(""))); !slices.Equal(got, slices.Sorted(slices.Values(wantOut))) {
					t.Errorf("%s %s output fields = %v, want %v", mode.name, tool.Name, got, wantOut)
				}
				if p, ok := decode(tool.InputSchema).Properties["visibility"]; ok {
					visibility = append(visibility, tool.Name+" input: "+p.Description)
				}
				if p, ok := out.Properties["visibility"]; ok {
					visibility = append(visibility, tool.Name+" output: "+p.Description)
				}
				if items := out.Properties["items"].Items; items != nil {
					visibility = append(visibility, tool.Name+" items: "+items.Properties["visibility"].Description)
				}
				if tool.Name == "list_artifacts" && strings.Contains(tool.Description, "teammates") != mode.teams {
					t.Errorf("%s list_artifacts description = %q", mode.name, tool.Description)
				}
			}
			for _, desc := range visibility {
				name, text, _ := strings.Cut(desc, ": ")
				// Every visibility the agent reads or writes names team
				// exactly when teams are on.
				if strings.Contains(text, "team") != mode.teams {
					t.Errorf("%s %s visibility description = %q", mode.name, name, text)
				}
			}
			if got := strings.Contains(f.cs.InitializeResult().Instructions, "acts as the user in one team"); got != mode.teams {
				t.Errorf("%s instructions describe the connection's team = %v", mode.name, got)
			}
			if got := strings.Contains(text(f.call(t, "get_artifact_guide", map[string]any{})), "Team: every member of this team"); got != mode.teams {
				t.Errorf("%s guide describes team visibility = %v", mode.name, got)
			}
		}
	})
}

// TestTeamScopedTokens: a token reads and writes only in its connection's
// team. With teams on it reads teammates' published team and link
// artifacts (author, mine: false) and updates only the user's own; with
// teams off it reads only the user's own.
func TestTeamScopedTokens(t *testing.T) {
	t.Parallel()
	testkit.EachDeployedWith(t, testkit.Options{Teams: true}, func(t *testing.T, kit *testkit.Env) {
		admin := kit.Owner(t, "admin", "Admin")
		author := kit.Owner(t, "author", "Author")
		reader := kit.Owner(t, "reader", "Reader")
		kit.Persona(t, author.ID, "alice", "Alice")
		kit.Persona(t, reader.ID, "rita", "Rita")
		other := kit.SharedTeam(t, admin, "Other", reader)
		post := func(a posts.Actor, persona string, st posts.Status, v posts.Visibility) string {
			return kit.Post(t, posts.CreateInput{Actor: a, Persona: persona, BodyMarkdown: "text", Status: st, Visibility: v}).ID
		}
		teamPost := post(kit.Actor(author.ID), "alice", posts.StatusPublished, posts.VisibilityTeam)
		linkPost := post(kit.Actor(author.ID), "alice", posts.StatusPublished, posts.VisibilityLink)
		privatePost := post(kit.Actor(author.ID), "alice", posts.StatusPublished, posts.VisibilityPrivate)
		teamDraft := post(kit.Actor(author.ID), "alice", posts.StatusDraft, posts.VisibilityTeam)
		own := post(kit.Actor(reader.ID), "rita", posts.StatusDraft, posts.VisibilityPrivate)
		elsewhere := post(posts.Actor{UserID: reader.ID, TeamID: other.ID}, "rita", posts.StatusPublished, posts.VisibilityTeam)

		on := memAs(t, kit, mcpserver.Options{Teams: kit.Identity}, reader.ID, kit.Team())
		authorToken := memAs(t, kit, mcpserver.Options{Teams: kit.Identity}, author.ID, kit.Team())
		g := ok[agentops.GroupResult](t, authorToken, "change_group", agentops.ChangeGroupInput{Action: "create", Kind: "series", Title: "Research"})
		mustContain(t, fails(t, on, "get_group", agentops.GetGroupInput{ID: g.ID}), "not found")
		g = ok[agentops.GroupResult](t, authorToken, "change_group", agentops.ChangeGroupInput{Action: "access", ID: g.ID, ExpectedVersion: g.Version, Visibility: "team"})
		g = ok[agentops.GroupResult](t, on, "change_group", agentops.ChangeGroupInput{Action: "add", ID: g.ID, ExpectedVersion: g.Version, ArtifactID: teamPost})
		if g.Mine || len(g.Items) != 1 || g.Items[0].ID != teamPost {
			t.Fatalf("group curation: %+v", g)
		}
		foreign := memAs(t, kit, mcpserver.Options{Teams: kit.Identity}, reader.ID, other.ID)
		mustContain(t, fails(t, foreign, "get_group", agentops.GetGroupInput{ID: g.ID}), "not found")
		if got := ok[agentops.ListGroupsResult](t, foreign, "list_groups", agentops.ListGroupsInput{}); got.Total != 0 {
			t.Fatal("other team's groups listed")
		}
		offPosts := posts.NewService(kit.DB, kit.Search, posts.Options{Now: kit.Clock.Now, PublicReads: true})
		off := memAs(t, kit, mcpserver.Options{Posts: offPosts}, reader.ID, kit.Team())

		got := ok[teamItem](t, on, "get_artifact", map[string]any{"id": teamPost})
		if got.Author != "Author" || got.Mine {
			t.Errorf("teammate's team post = %+v, want author Author, mine false", got)
		}
		// A teammate's private post or team draft, and the user's own post
		// in another team.
		for _, id := range []string{privatePost, teamDraft, elsewhere} {
			mustContain(t, fails(t, on, "get_artifact", map[string]any{"id": id}), "not found")
		}
		ids := func(l teamList) []string {
			out := make([]string, 0, len(l.Items))
			for _, it := range l.Items {
				out = append(out, it.ID)
			}
			return slices.Sorted(slices.Values(out))
		}
		for _, tc := range []struct {
			name string
			f    fixture
			args map[string]any
			want []string
		}{
			{"on default", on, nil, []string{teamPost, linkPost, own}},
			{"on mine", on, map[string]any{"scope": "mine"}, []string{own}},
			{"on persona implies mine", on, map[string]any{"persona": "rita"}, []string{own}},
			{"off default", off, nil, []string{own}},
		} {
			if got, want := ids(ok[teamList](t, tc.f, "list_artifacts", tc.args)), slices.Sorted(slices.Values(tc.want)); !slices.Equal(got, want) {
				t.Errorf("%s list = %v, want %v", tc.name, got, want)
			}
		}
		mustContain(t, fails(t, on, "update_artifact", map[string]any{"id": teamPost, "title": "mine now"}),
			"was written by Author; only its author can change it")
		mustContain(t, fails(t, on, "archive_artifact", map[string]any{"id": teamPost, "archived": true}), "only its author can change it")
		mustContain(t, fails(t, on, "archive_artifact", map[string]any{"id": elsewhere, "archived": true}), "not found")
		ok[agentops.ArchivePostResult](t, on, "archive_artifact", map[string]any{"id": own, "archived": true})
		if got := ids(ok[teamList](t, on, "list_artifacts", map[string]any{"archived": "only"})); !slices.Equal(got, []string{own}) {
			t.Errorf("archived list = %v, want %s", got, own)
		}
		if got := ids(ok[teamList](t, on, "list_artifacts", map[string]any{"scope": "mine"})); len(got) != 0 {
			t.Errorf("default list has the archived artifact: %v", got)
		}
		ok[agentops.ArchivePostResult](t, on, "archive_artifact", map[string]any{"id": own, "archived": false})
		mustContain(t, fails(t, on, "update_artifact", map[string]any{"id": privatePost, "title": "x"}), "not found")
		mustContain(t, fails(t, off, "get_artifact", map[string]any{"id": linkPost}), "not found")
		if p := ok[teamPersonas](t, on, "list_personas", nil); p.Team == nil || p.Team.Name != testkit.InstallationTeamName {
			t.Errorf("list_personas team = %+v", p.Team)
		}
	})
}
