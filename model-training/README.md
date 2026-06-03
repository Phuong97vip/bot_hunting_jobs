# Local Model Training

This workspace builds local FastText `.ftz` models used by the scrapers.

## Social Hiring Model

The social-hiring model predicts whether a social post is an employer/recruiter hiring post or non-hiring content such as tutorials, open-to-work posts, portfolio posts, or general tech discussion.

Training data:

- `model-training/data/social_hiring_samples.jsonl`
- `model-training/data/social_hiring_hard_examples.jsonl`

Train:

```bash
python3 model-training/scripts/train_social_hiring.py
```

This writes:

- `scrapers/js/models/social-hiring.ftz`
- `scrapers/js/models/social-hiring.fasttext.json`
- `model-training/build/social-hiring/train.txt`
- `model-training/build/social-hiring/valid.txt`

Runtime:

- Go calls `scrapers/js/python/social_hiring_predict.py` through `python3`.
- The predictor loads `scrapers/js/models/social-hiring.ftz`.
- GitHub Actions runs this training script before scraping, so Go and JS both use the model generated from the tracked `model-training/data` samples in that workflow run.

## Location Policy Model

The model predicts policy labels such as `allow_remote`, `allow_hcm`, `deny_remote`, and `other_only`.
It does not try to extract an exact location span. Runtime code uses these labels for allow/reject decisions and a canonical display value.

Training data:

- `model-training/data/location_policy_seeds.json`
- `model-training/data/location_policy_groq_observations.jsonl`

The JSONL observations are real Groq-reviewed examples. Their labels should describe only the location policy, not the final Groq rejection reason; for example a senior remote-global job is still `allow_remote`/`allow_global` for this model.

## Setup

```bash
cd "/home/williamdang/Go Test Projects/autonomous-job-hunter"

python3 -m venv model-training/.venv
source model-training/.venv/bin/activate
pip install -r model-training/requirements.txt
```

## Build Dataset

```bash
python model-training/scripts/build_location_policy_dataset.py
```

This writes:

- `model-training/build/location-policy/train.txt`
- `model-training/build/location-policy/valid.txt`
- `model-training/build/location-policy/summary.json`

## Train

```bash
python model-training/scripts/train_location_policy.py \
  --train model-training/build/location-policy/train.txt \
  --valid model-training/build/location-policy/valid.txt \
  --out scrapers/js/models/location-policy.ftz \
  --meta scrapers/js/models/location-policy.fasttext.json
```

## Evaluate

```bash
python model-training/scripts/evaluate_location_policy.py \
  --model scrapers/js/models/location-policy.ftz \
  --valid model-training/build/location-policy/valid.txt
```

## Runtime

The Go scraper calls `scrapers/js/python/location_policy_predict.py` through `python3`.
If `scrapers/js/models/location-policy.ftz` is missing, the scraper keeps location permissive as `Unknown` instead of inventing a location.
