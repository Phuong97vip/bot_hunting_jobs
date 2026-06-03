create table if not exists public.job_notification_deliveries (
  id uuid not null default gen_random_uuid(),
  user_id uuid not null references public.users(id) on delete cascade,
  job_id uuid not null references public.jobs(id) on delete cascade,
  channel text not null default 'telegram',
  status text not null default 'sent',
  telegram_message_id text,
  error_msg text not null default '',
  sent_at timestamp with time zone,
  created_at timestamp with time zone not null default now(),
  updated_at timestamp with time zone not null default now(),
  constraint job_notification_deliveries_pkey primary key (id),
  constraint job_notification_deliveries_unique unique (user_id, job_id, channel)
);

create index if not exists job_notification_deliveries_user_id_idx
  on public.job_notification_deliveries (user_id);

create index if not exists job_notification_deliveries_job_id_idx
  on public.job_notification_deliveries (job_id);

create index if not exists job_notification_deliveries_status_idx
  on public.job_notification_deliveries (status);
