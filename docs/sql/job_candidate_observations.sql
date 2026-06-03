create table if not exists public.job_candidate_observations (
  id uuid primary key default gen_random_uuid(),

  source text not null,
  external_id text not null,
  url text not null default '',
  content_hash text not null,

  raw_text text not null,
  raw_html text null,
  raw_payload jsonb not null default '{}'::jsonb,

  title_guess text not null default '',
  company_guess text not null default '',
  location_guess text not null default '',
  salary_guess text not null default '',
  posted_at_guess text not null default '',
  tech_stack_guess text[] not null default '{}'::text[],

  stage text not null,
  decision text not null,
  reason text not null default '',

  model_name text not null default '',
  model_version text not null default '',
  model_input text not null default '',
  model_output jsonb not null default '{}'::jsonb,
  model_confidence double precision null,

  normalized jsonb not null default '{}'::jsonb,

  human_status text not null default 'unreviewed',
  human_labels jsonb not null default '{}'::jsonb,
  reviewed_at timestamptz null,
  reviewed_by text null,

  created_at timestamptz not null default now(),

  constraint job_candidate_observations_unique
    unique (source, external_id, content_hash, stage)
);

create index if not exists job_candidate_observations_created_at_idx
  on public.job_candidate_observations (created_at);

create index if not exists job_candidate_observations_stage_decision_idx
  on public.job_candidate_observations (stage, decision);

create index if not exists job_candidate_observations_human_status_idx
  on public.job_candidate_observations (human_status);

create index if not exists job_candidate_observations_model_name_idx
  on public.job_candidate_observations (model_name);
