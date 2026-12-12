# Laravel Go Ban

[![Release](https://img.shields.io/github/v/release/jeffersongoncalves/laravel-go-ban?style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-ban/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/jeffersongoncalves/laravel-go-ban/tests.yml?branch=main&label=tests&style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-ban/actions/workflows/tests.yml)
[![License](https://img.shields.io/github/license/jeffersongoncalves/laravel-go-ban?style=flat-square)](LICENSE.md)

Ban and unban any model of a [Laravel for Go](https://go.laravel.com) app: a ban row per ban (who, why, until when), a `banned_at` column on the model's own table, middleware that keeps banned users out, and a command that lifts expired bans.

Go take on [cybercog/laravel-ban](https://github.com/cybercog/laravel-ban). Go has no model classes, so a model is a `Subject`: its table and its id. The table is the morph type stored in `bans.bannable_type`.

> Laravel for Go is in beta (0.x). This module follows it and may break with it until 1.0.

## Installation

```bash
go get github.com/jeffersongoncalves/laravel-go-ban
```

```go
import "github.com/jeffersongoncalves/laravel-go-ban"

laravel.Options{
	Packages:   []laravel.Package{ban.New()},
	Migrations: []db.Migration{ /* your users table */ ban.BannedAtColumn("users")},
}
```

The package registers the `bans` migration, the `ban:delete-expired` command and runs it every minute (`ban.New()` then `.Schedule = false` to schedule it yourself). Each bannable table needs a nullable `banned_at` timestamp: `BannedAtColumn(table)` adds it (rename the migration if your table's own migration sorts after it). Run `laravel migrate`.

## Usage

```go
s := ban.Of("users", user.ID)

until := time.Now().Add(7 * 24 * time.Hour)
admin := ban.Of("admins", adminID)
b, err := ban.BanModel(ctx, s, ban.Options{Comment: "spam", ExpiredAt: &until, CreatedBy: &admin}) // ExpiredAt nil = permanent
banned, err := ban.IsBanned(ctx, s)
bans, err := ban.Bans(ctx, s) // active bans, newest first
err = ban.Unban(ctx, s)        // lifts every active ban (soft delete) and clears banned_at

users, err := ban.WithoutBanned(model.Query[User]()).Get(ctx) // or ban.OnlyBanned
```

`ban.Banned` and `ban.Unbanned` are dispatched as events. `ban:delete-expired` lifts the bans whose `expired_at` has passed and unbans the models left with no active ban.

### Middleware

Put it after your authentication middleware; `Table` defaults to `users`.

```go
route.Get("/dashboard", dashboard).Middleware(auth.Session[User]{}, ban.ForbidBanned{}) // 403 "This account is blocked."
route.Get("/dashboard", dashboard).Middleware(auth.Session[User]{}, ban.LogOutBanned{}) // logs out, redirects back
```

## Errors

Every function returns an `error` (a database failure). In the middleware it fails the request.

## Testing

```bash
go test ./...
```

## License

MIT. See [LICENSE.md](LICENSE.md).
