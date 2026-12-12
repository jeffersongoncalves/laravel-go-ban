// Package ban bans and unbans any model of a Laravel for Go app: a ban row per ban (who, why,
// until when) and a banned_at column on the model's own table, plus middleware that keeps
// banned users out and a command that lifts expired bans.
//
// A take on cybercog/laravel-ban. Go has no model classes, so a model is a Subject: its table
// and its id. The table is also the morph type stored in bans.bannable_type.
package ban

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/schedule"
	"go.laravel.com/schema"
	"go.laravel.com/web"
)

// Subject is a bannable model: its table (users) and its id.
type Subject struct {
	Table string
	ID    string
}

// Of returns the subject table/id; id is formatted with fmt.Sprint, so int, UUID and ULID keys fit.
func Of(table string, id any) Subject { return Subject{Table: table, ID: fmt.Sprint(id)} }

// Ban is one ban of a model. ExpiredAt nil = permanent. Lifting it soft-deletes the row.
type Ban struct {
	ID            int64      `json:"id"`
	BannableType  string     `json:"bannable_type"`
	BannableID    string     `json:"bannable_id"`
	CreatedByType *string    `json:"created_by_type"`
	CreatedByID   *string    `json:"created_by_id"`
	Comment       *string    `json:"comment"`
	ExpiredAt     *time.Time `json:"expired_at"`
	DeletedAt     *time.Time `json:"deleted_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func (Ban) TableName() string { return "bans" }

// IsPermanent reports a ban without an end.
func (b Ban) IsPermanent() bool { return b.ExpiredAt == nil }

// IsTemporary reports a ban with an end.
func (b Ban) IsTemporary() bool { return b.ExpiredAt != nil }

// Options are the optional fields of a ban.
type Options struct {
	Comment   string
	ExpiredAt *time.Time // nil = permanent
	CreatedBy *Subject   // who banned (an admin), nil = the system
}

// Banned is dispatched after a model is banned.
type Banned struct {
	Subject Subject
	Ban     Ban
}

// Unbanned is dispatched after a model's bans are lifted.
type Unbanned struct {
	Subject Subject
}

// Migrations creates the bans table. Each bannable table also needs a banned_at column:
// add BannedAtColumn("users") to your migrations.
var Migrations = []db.Migration{{Name: "2026_12_12_300000_create_bans_table", Run: func(ctx context.Context) error {
	return schema.Create(ctx, "bans", func(t *schema.Blueprint) {
		t.ID()
		t.String("bannable_type")
		t.String("bannable_id")
		t.String("created_by_type").Nullable()
		t.String("created_by_id").Nullable()
		t.Text("comment").Nullable()
		t.Timestamp("expired_at").Nullable().Index()
		t.Timestamps()
		t.Timestamp("deleted_at").Nullable()
		t.Index("bannable_type", "bannable_id")
		t.Index("created_by_type", "created_by_id")
	})
}}}

// BannedAtColumn is a migration adding the nullable banned_at timestamp to a bannable table.
func BannedAtColumn(table string) db.Migration {
	return db.Migration{Name: "2026_12_12_300001_add_banned_at_to_" + table + "_table", Run: func(ctx context.Context) error {
		return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Timestamp("banned_at").Nullable() })
	}}
}

// Package installs the migration, the ban:delete-expired command and its schedule.
type Package struct {
	// Schedule runs ban:delete-expired every minute (default true).
	Schedule bool
}

// New returns the package.
func New() *Package { return &Package{Schedule: true} }

func (p *Package) Register(app *laravel.Registrar) error {
	app.Migrations(Migrations...)
	app.Commands(DeleteExpiredCommand{})
	if p.Schedule {
		app.Schedule(func(_ context.Context, s *schedule.Schedule) {
			s.Call("ban:delete-expired", func(ctx context.Context) error {
				_, err := DeleteExpired(ctx)
				return err
			}).EveryMinute()
		})
	}
	return nil
}

// BanModel bans a model: a ban row, banned_at set on its table, and Banned dispatched.
func BanModel(ctx context.Context, s Subject, opts Options) (Ban, error) {
	b := Ban{BannableType: s.Table, BannableID: s.ID, ExpiredAt: opts.ExpiredAt}
	if opts.Comment != "" {
		b.Comment = &opts.Comment
	}
	if opts.CreatedBy != nil {
		b.CreatedByType, b.CreatedByID = &opts.CreatedBy.Table, &opts.CreatedBy.ID
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := model.Create(ctx, &b); err != nil {
			return err
		}
		_, err := db.Table(s.Table).WhereEq("id", s.ID).Update(ctx, db.Values{"banned_at": time.Now().UTC()})
		return err
	})
	if err != nil {
		return b, err
	}
	return b, event.Dispatch(ctx, Banned{Subject: s, Ban: b})
}

// Unban lifts every active ban of a model (soft delete), clears banned_at and dispatches Unbanned.
func Unban(ctx context.Context, s Subject) error {
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := active(s).Update(ctx, db.Values{"deleted_at": time.Now().UTC()}); err != nil {
			return err
		}
		_, err := db.Table(s.Table).WhereEq("id", s.ID).Update(ctx, db.Values{"banned_at": nil})
		return err
	})
	if err != nil {
		return err
	}
	return event.Dispatch(ctx, Unbanned{Subject: s})
}

func active(s Subject) *model.Builder[Ban] {
	return model.Query[Ban]().WhereEq("bannable_type", s.Table).WhereEq("bannable_id", s.ID).WhereNull("deleted_at")
}

// IsBanned reports a model whose banned_at is set.
func IsBanned(ctx context.Context, s Subject) (bool, error) {
	return db.Table(s.Table).WhereEq("id", s.ID).WhereNotNull("banned_at").Exists(ctx)
}

// Bans lists a model's active bans, newest first.
func Bans(ctx context.Context, s Subject) ([]Ban, error) {
	return active(s).OrderByDesc("id").Get(ctx)
}

// OnlyBanned narrows a query of a bannable table to banned rows; WithoutBanned to the others.
func OnlyBanned[T any](q *model.Builder[T]) *model.Builder[T] { return q.WhereNotNull("banned_at") }

// WithoutBanned narrows a query of a bannable table to rows that aren't banned.
func WithoutBanned[T any](q *model.Builder[T]) *model.Builder[T] { return q.WhereNull("banned_at") }

// DeleteExpired lifts every ban whose expired_at has passed, then unbans the models left with
// no active ban. It returns how many models were unbanned.
func DeleteExpired(ctx context.Context) (int, error) {
	expired, err := model.Query[Ban]().WhereNull("deleted_at").WhereNotNull("expired_at").
		WhereLe("expired_at", time.Now().UTC()).Get(ctx)
	if err != nil || len(expired) == 0 {
		return 0, err
	}
	ids := make([]int64, len(expired))
	subjects := map[Subject]bool{}
	for i, b := range expired {
		ids[i] = b.ID
		subjects[Subject{b.BannableType, b.BannableID}] = true
	}
	if _, err := model.Query[Ban]().WhereIn("id", ids).Update(ctx, db.Values{"deleted_at": time.Now().UTC()}); err != nil {
		return 0, err
	}
	unbanned := 0
	for s := range subjects {
		left, err := active(s).Exists(ctx)
		if err != nil {
			return unbanned, err
		}
		if left {
			continue
		}
		if err := Unban(ctx, s); err != nil {
			return unbanned, err
		}
		unbanned++
	}
	return unbanned, nil
}

// DeleteExpiredCommand is ban:delete-expired.
type DeleteExpiredCommand struct{}

func (DeleteExpiredCommand) Name() string        { return "ban:delete-expired" }
func (DeleteExpiredCommand) Description() string { return "Lift the bans whose expiry has passed" }
func (DeleteExpiredCommand) Run(ctx context.Context, out *console.Console) error {
	n, err := DeleteExpired(ctx)
	if err != nil {
		return err
	}
	out.Infof("Unbanned %d model(s).", n)
	return nil
}

// Message is what a banned user is told.
const Message = "This account is blocked."

// ForbidBanned answers 403 to a signed-in user whose row in Table is banned.
type ForbidBanned struct {
	Table string // default users
}

func (m ForbidBanned) Handle(r *web.Request, next web.Next) *web.Response {
	banned, err := currentBanned(r, m.Table)
	if err != nil {
		return web.Fail(err)
	}
	if banned {
		return web.Text(Message).WithStatus(http.StatusForbidden)
	}
	return next(r)
}

// LogOutBanned logs a banned signed-in user out and redirects back (or to /).
type LogOutBanned struct {
	Table string // default users
}

func (m LogOutBanned) Handle(r *web.Request, next web.Next) *web.Response {
	banned, err := currentBanned(r, m.Table)
	if err != nil {
		return web.Fail(err)
	}
	if !banned {
		return next(r)
	}
	if err := auth.Logout(r); err != nil {
		return web.Fail(err)
	}
	return web.Redirect(cmp.Or(r.Referer(), "/"))
}

func currentBanned(r *web.Request, table string) (bool, error) {
	id := auth.ID(r)
	if id == "" {
		return false, nil
	}
	if table == "" {
		table = "users"
	}
	return IsBanned(r, Subject{Table: table, ID: id})
}
