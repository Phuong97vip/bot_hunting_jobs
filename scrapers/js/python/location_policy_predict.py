from __future__ import annotations

import json
import os
import sys
from functools import lru_cache
from pathlib import Path

import fasttext

KNOWN_LABELS = [
    "allow_remote",
    "allow_global",
    "allow_hcm",
    "allow_cantho",
    "deny_remote",
    "other_only",
    "unknown_location",
]

ALLOW_LABELS = ["allow_remote", "allow_global", "allow_hcm", "allow_cantho"]
REJECT_LABELS = ["other_only"]
DEFAULT_THRESHOLD = 0.5


def model_path() -> Path:
    override = os.environ.get("LOCATION_POLICY_MODEL")
    if override:
        return Path(override).resolve()
    return Path(__file__).resolve().parent.parent / "models" / "location-policy.ftz"


@lru_cache(maxsize=1)
def load_model():
    return fasttext.load_model(str(model_path()))


def clean_text(text: str) -> str:
    return (text or "").replace("\n", " ").replace("\r", " ").strip()


def best_score(labels: dict[str, float], candidates: list[str]) -> float:
    return max((labels.get(label, 0.0) for label in candidates), default=0.0)


def choose_display(labels: dict[str, float], threshold: float) -> str:
    ordered = [
        ("allow_remote", "Remote"),
        ("allow_global", "Global"),
        ("allow_hcm", "Ho Chi Minh"),
        ("allow_cantho", "Can Tho"),
        ("other_only", "Other"),
        ("unknown_location", "Unknown"),
    ]
    for label, display in ordered:
        if labels.get(label, 0.0) >= threshold:
            return display
    return "Unknown"


def classify_text(text: str, threshold: float = DEFAULT_THRESHOLD) -> dict:
    model = load_model()
    labels, scores = model.predict(clean_text(text), k=len(KNOWN_LABELS), threshold=0.0)
    score_map = {label: 0.0 for label in KNOWN_LABELS}
    for label, score in zip(labels, scores):
        score_map[label.replace("__label__", "")] = float(score)

    allow_score = best_score(score_map, ALLOW_LABELS)
    reject_score = best_score(score_map, REJECT_LABELS)
    unknown_score = score_map.get("unknown_location", 0.0)

    if allow_score >= threshold:
        decision = "allow"
    elif reject_score >= threshold:
        decision = "reject"
    elif unknown_score >= threshold:
        decision = "unknown"
    else:
        decision = "unknown"

    return {
        "labels": score_map,
        "decision": decision,
        "display": choose_display(score_map, threshold),
        "source": "fasttext-location-policy",
    }


def main() -> int:
    payload = json.loads(sys.stdin.read() or "{}")
    text = payload.get("text", "")
    threshold = float(payload.get("threshold", DEFAULT_THRESHOLD))
    sys.stdout.write(json.dumps(classify_text(text, threshold)))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
