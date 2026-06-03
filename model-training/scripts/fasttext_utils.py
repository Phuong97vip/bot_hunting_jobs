from __future__ import annotations

import json
from collections import Counter
from pathlib import Path
from typing import Iterable


def repo_root() -> Path:
    return Path(__file__).resolve().parents[2]


def normalize_text(value: str) -> str:
    return " ".join((value or "").split()).strip()


def load_jsonl(path: Path) -> list[dict]:
    rows: list[dict] = []
    if not path.exists():
        return rows

    with path.open("r", encoding="utf-8") as handle:
        for line_number, line in enumerate(handle, 1):
            line = line.strip()
            if not line:
                continue
            try:
                rows.append(json.loads(line))
            except json.JSONDecodeError as exc:
                raise ValueError(f"{path}:{line_number}: invalid JSONL row") from exc
    return rows


def write_json(path: Path, payload: object) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def parse_fasttext_file(path: Path) -> list[tuple[set[str], str]]:
    rows: list[tuple[set[str], str]] = []
    for raw in path.read_text(encoding="utf-8").splitlines():
        if not raw.strip():
            continue
        parts = raw.split()
        labels = {part.replace("__label__", "") for part in parts if part.startswith("__label__")}
        text = " ".join(part for part in parts if not part.startswith("__label__"))
        rows.append((labels, text))
    return rows


def predict_ranked(model, text: str, k: int = 2) -> list[tuple[str, float]]:
    labels, scores = model.predict(normalize_text(text), k=k)
    return [
        (label.replace("__label__", ""), float(score))
        for label, score in zip(labels, scores)
    ]


def predict_top(model, text: str) -> tuple[str, float, float]:
    ranked = predict_ranked(model, text, k=2)
    top_label, top_score = ranked[0]
    runner_up = ranked[1][1] if len(ranked) > 1 else 1.0 - top_score
    return top_label, top_score, top_score - runner_up


def classification_metrics(labels: Iterable[str], expected_predicted: Iterable[tuple[str, str]]) -> dict:
    per_label = {label: {"tp": 0, "fp": 0, "fn": 0} for label in sorted(labels)}
    total = 0
    correct = 0

    for expected, predicted in expected_predicted:
        total += 1
        if predicted == expected:
            correct += 1
            per_label[expected]["tp"] += 1
        else:
            per_label[predicted]["fp"] += 1
            per_label[expected]["fn"] += 1

    metrics = {"accuracy": correct / total if total else 0.0, "total": total}
    for label, stats in per_label.items():
        precision = stats["tp"] / (stats["tp"] + stats["fp"]) if stats["tp"] + stats["fp"] else 0.0
        recall = stats["tp"] / (stats["tp"] + stats["fn"]) if stats["tp"] + stats["fn"] else 0.0
        f1 = 2 * precision * recall / (precision + recall) if precision + recall else 0.0
        metrics[label] = {**stats, "precision": precision, "recall": recall, "f1": f1}
    return metrics


def evaluate_multilabel_fasttext(model, valid_path: Path, threshold: float) -> dict:
    rows = parse_fasttext_file(valid_path)
    all_labels = sorted({label for labels, _ in rows for label in labels})
    stats = {label: {"tp": 0, "fp": 0, "fn": 0} for label in all_labels}
    exact = 0

    for expected, text in rows:
        labels, _ = model.predict(text, k=len(all_labels), threshold=threshold)
        predicted = {label.replace("__label__", "") for label in labels}
        if predicted == expected:
            exact += 1
        for label in all_labels:
            if label in expected and label in predicted:
                stats[label]["tp"] += 1
            elif label not in expected and label in predicted:
                stats[label]["fp"] += 1
            elif label in expected and label not in predicted:
                stats[label]["fn"] += 1

    label_metrics = {}
    for label, values in stats.items():
        tp, fp, fn = values["tp"], values["fp"], values["fn"]
        precision = tp / (tp + fp) if tp + fp else 0.0
        recall = tp / (tp + fn) if tp + fn else 0.0
        f1 = 2 * precision * recall / (precision + recall) if precision + recall else 0.0
        label_metrics[label] = {**values, "precision": precision, "recall": recall, "f1": f1}

    return {
        "threshold": threshold,
        "total": len(rows),
        "exact_match_accuracy": exact / len(rows) if rows else 0.0,
        "labels": label_metrics,
    }


def summarize_labeled_rows(samples: list[dict]) -> dict:
    return {
        "total_samples": len(samples),
        "label_counts": dict(Counter(sample["label"] for sample in samples)),
        "source_counts": dict(Counter(sample["source"] for sample in samples)),
    }
