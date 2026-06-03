#!/usr/bin/env python3
from __future__ import annotations

import argparse
import random
from datetime import datetime, timezone
from pathlib import Path

import fasttext

from fasttext_utils import (
    classification_metrics,
    load_jsonl,
    normalize_text,
    predict_top,
    repo_root,
    summarize_labeled_rows,
    write_json,
)

LABELS = ("hiring", "non_hiring")
LABEL_SET = set(LABELS)


def load_samples(paths: list[Path]) -> list[dict]:
    samples: list[dict] = []
    for path in paths:
        for row in load_jsonl(path):
            label = (row.get("label") or "").strip()
            text = normalize_text(row.get("text") or "")
            if label not in LABEL_SET or not text:
                continue
            samples.append(
                {
                    "label": label,
                    "text": text,
                    "source": (row.get("source") or path.stem).strip(),
                }
            )

    deduped: dict[tuple[str, str], dict] = {}
    for sample in samples:
        deduped.setdefault((sample["label"], sample["text"].casefold()), sample)
    return list(deduped.values())


def split_dataset(samples: list[dict], seed: int, valid_ratio: float) -> tuple[list[dict], list[dict]]:
    grouped = {label: [] for label in LABELS}
    for sample in samples:
        grouped[sample["label"]].append(sample)

    rng = random.Random(seed)
    train: list[dict] = []
    valid: list[dict] = []
    for label_samples in grouped.values():
        rng.shuffle(label_samples)
        valid_size = max(1, round(len(label_samples) * valid_ratio))
        valid.extend(label_samples[:valid_size])
        train.extend(label_samples[valid_size:])

    rng.shuffle(train)
    rng.shuffle(valid)
    return train, valid


def write_fasttext_dataset(path: Path, samples: list[dict]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("w", encoding="utf-8") as handle:
        for sample in samples:
            handle.write(f"__label__{sample['label']} {sample['text']}\n")


def evaluate(model: fasttext.FastText._FastText, samples: list[dict]) -> tuple[dict, list[dict]]:
    rows: list[dict] = []
    expected_predicted: list[tuple[str, str]] = []

    for sample in samples:
        predicted, confidence, margin = predict_top(model, sample["text"])
        expected_predicted.append((sample["label"], predicted))
        rows.append(
            {
                "label": sample["label"],
                "predicted": predicted,
                "confidence": round(confidence, 6),
                "margin": round(margin, 6),
                "source": sample["source"],
                "text": sample["text"],
            }
        )

    return classification_metrics(LABELS, expected_predicted), rows


def main() -> int:
    root = repo_root()
    parser = argparse.ArgumentParser(description="Train the local social-hiring fastText model")
    parser.add_argument(
        "--data",
        action="append",
        type=Path,
        default=None,
        help="JSONL sample file. Can be provided multiple times.",
    )
    parser.add_argument("--out", type=Path, default=root / "scrapers" / "js" / "models" / "social-hiring.ftz")
    parser.add_argument("--meta", type=Path, default=root / "scrapers" / "js" / "models" / "social-hiring.fasttext.json")
    parser.add_argument("--build-dir", type=Path, default=root / "model-training" / "build" / "social-hiring")
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--valid-ratio", type=float, default=0.2)
    args = parser.parse_args()

    data_paths = args.data or [
        root / "model-training" / "data" / "social_hiring_samples.jsonl",
        root / "model-training" / "data" / "social_hiring_hard_examples.jsonl",
    ]
    samples = load_samples(data_paths)
    if not samples:
        raise SystemExit("No valid training samples found.")

    train_samples, valid_samples = split_dataset(samples, args.seed, args.valid_ratio)
    train_path = args.build_dir / "train.txt"
    valid_path = args.build_dir / "valid.txt"
    write_fasttext_dataset(train_path, train_samples)
    write_fasttext_dataset(valid_path, valid_samples)

    model = fasttext.train_supervised(
        input=str(train_path),
        epoch=50,
        lr=0.7,
        wordNgrams=2,
        dim=96,
        minn=2,
        maxn=5,
        loss="ova",
        thread=1,
    )
    model.quantize(input=str(train_path), retrain=True, cutoff=20000, qnorm=True, thread=1)

    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.meta.parent.mkdir(parents=True, exist_ok=True)
    model.save_model(str(args.out))

    metrics, predictions = evaluate(model, valid_samples)
    hard_examples = [
        sample for sample in samples if sample["source"] == "facebook_false_negative_2026_05_28"
    ]
    hard_metrics, hard_predictions = evaluate(model, hard_examples)

    metadata = {
        "createdAt": datetime.now(timezone.utc).isoformat(),
        "dataset": summarize_labeled_rows(samples),
        "train": summarize_labeled_rows(train_samples),
        "valid": summarize_labeled_rows(valid_samples),
        "metrics": metrics,
        "hardExampleMetrics": hard_metrics,
        "artifacts": {
            "ftz": str(args.out.relative_to(root)),
            "train": str(train_path.relative_to(root)),
            "valid": str(valid_path.relative_to(root)),
        },
        "training": {
            "seed": args.seed,
            "validRatio": args.valid_ratio,
            "epoch": 50,
            "lr": 0.7,
            "wordNgrams": 2,
            "dim": 96,
            "minn": 2,
            "maxn": 5,
            "loss": "ova",
        },
    }

    write_json(args.meta, metadata)
    write_json(args.build_dir / "validation-predictions.json", predictions)
    write_json(args.build_dir / "hard-example-predictions.json", hard_predictions)

    print("Training complete.")
    print(f"Samples: {len(samples)}")
    print(f"Validation accuracy: {metrics['accuracy']:.3f}")
    print(f"Hiring F1: {metrics['hiring']['f1']:.3f}")
    print(f"Hard-example recall: {hard_metrics['hiring']['recall']:.3f}")
    print(f"Model: {args.out}")
    print(f"Metadata: {args.meta}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
