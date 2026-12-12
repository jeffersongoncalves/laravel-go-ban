package ban_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	"github.com/jeffersongoncalves/laravel-go-ban"
)

type User struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	BannedAt *time.Time `json:"banned_at"`
}

func (User) TableName() string         { return "users" }
func (u User) AuthIdentifier() string  { return strconv.FormatInt(u.ID, 10) }
func (User) AuthPassword() string      { return "" }
func (User) AuthRememberToken() string { return "" }

var usersTable = db.Migration{Name: "2026_01_01_000000_create_users_table", Run: func(ctx context.Context) error {
	return schema.Create(ctx, "users", func(t *schema.Blueprint) { t.ID(); t.String("name") })
}}

func newApp(t *testing.T) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{
		Drivers:    []db.Driver{sqlite.Driver},
		Packages:   []laravel.Package{ban.New()},
		Migrations: []db.Migration{usersTable, ban.BannedAtColumn("users")},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/home", func(*web.Request) *web.Response { return web.Text("home") }).
				Middleware(auth.Session[User]{}, ban.ForbidBanned{})
		}},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}), laraveltest.RefreshDatabase)
}

func TestBanUnbanAndMiddleware(t *testing.T) {
	client := newApp(t)
	events := eventtest.New(client)
	ctx := client.Context()
	user := User{Name: "Ana"}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatal(err)
	}
	s := ban.Of("users", user.ID)
	client.ActingAs(&user).Get("/home").AssertOK()

	admin := ban.Of("admins", 9)
	b, err := ban.BanModel(ctx, s, ban.Options{Comment: "spam", CreatedBy: &admin})
	if err != nil || !b.IsPermanent() || *b.CreatedByID != "9" {
		t.Fatalf("ban = %+v, %v", b, err)
	}
	events.AssertDispatched(func(e ban.Banned) bool { return e.Subject == s })
	if banned, _ := ban.IsBanned(ctx, s); !banned {
		t.Fatal("not banned")
	}
	client.ActingAs(&user).Get("/home").AssertForbidden().AssertSee(ban.Message)
	if n, _ := ban.OnlyBanned(model.Query[User]()).Count(ctx); n != 1 {
		t.Fatalf("only banned = %d", n)
	}

	if err := ban.Unban(ctx, s); err != nil {
		t.Fatal(err)
	}
	if list, _ := ban.Bans(ctx, s); len(list) != 0 {
		t.Fatalf("bans left: %+v", list)
	}
	client.ActingAs(&user).Get("/home").AssertOK()
}

func TestDeleteExpiredKeepsOtherActiveBans(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	a, b := User{Name: "a"}, User{Name: "b"}
	_ = model.Create(ctx, &a)
	_ = model.Create(ctx, &b)
	past := time.Now().UTC().Add(-time.Minute)
	ban.BanModel(ctx, ban.Of("users", a.ID), ban.Options{ExpiredAt: &past})
	ban.BanModel(ctx, ban.Of("users", b.ID), ban.Options{ExpiredAt: &past})
	ban.BanModel(ctx, ban.Of("users", b.ID), ban.Options{}) // and a permanent one

	n, err := ban.DeleteExpired(ctx)
	if err != nil || n != 1 {
		t.Fatalf("unbanned = %d, %v", n, err)
	}
	if banned, _ := ban.IsBanned(ctx, ban.Of("users", a.ID)); banned {
		t.Fatal("a still banned")
	}
	if banned, _ := ban.IsBanned(ctx, ban.Of("users", b.ID)); !banned {
		t.Fatal("b lost its permanent ban")
	}
}
