# Telegram Bot Webhook

Cloudflare Worker for realtime Telegram command handling. It enrolls users and
stores level preferences in Supabase. The GitHub Actions scraper remains
responsible for scraping, validating, saving, and sending job notifications.

Required Worker secrets:

- `TELEGRAM_BOT_TOKEN`
- `TELEGRAM_WEBHOOK_SECRET`
- `SUPABASE_URL`
- `SUPABASE_SERVICE_ROLE_KEY`

Routes:

- `POST /telegram/webhook`
- `GET /health`

Recommended Supabase migration for exact multi-level preferences:

```sql
alter table public.user_job_preferences
  add column if not exists level_ranks smallint[] null;

update public.user_job_preferences
set level_ranks = case
  when max_level_rank is null then (
    select array_agg(rank::smallint)
    from generate_series(min_level_rank, 6) as rank
  )
  else (
    select array_agg(rank::smallint)
    from generate_series(min_level_rank, max_level_rank) as rank
  )
end
where level_ranks is null;
```

Telegram commands to expose through BotFather:

- `start` - Giới thiệu bot và hướng dẫn sử dụng
- `levels` - Cấu hình level job muốn nhận
