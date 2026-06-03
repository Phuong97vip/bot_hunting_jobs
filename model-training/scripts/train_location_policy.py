from __future__ import annotations

import argparse
from datetime import datetime, timezone
from pathlib import Path

import fasttext

from fasttext_utils import evaluate_multilabel_fasttext, write_json


def main() -> int:
    parser = argparse.ArgumentParser(description="Train and compress the location-policy FastText model.")
    parser.add_argument("--train", required=True)
    parser.add_argument("--valid", required=True)
    parser.add_argument("--out", required=True)
    parser.add_argument("--meta", required=True)
    parser.add_argument("--epoch", type=int, default=40)
    parser.add_argument("--lr", type=float, default=0.35)
    parser.add_argument("--word-ngrams", type=int, default=2)
    parser.add_argument("--dim", type=int, default=64)
    parser.add_argument("--min-count", type=int, default=1)
    parser.add_argument("--threshold", type=float, default=0.5)
    args = parser.parse_args()

    train_path = Path(args.train)
    valid_path = Path(args.valid)
    out_path = Path(args.out)
    meta_path = Path(args.meta)

    model = fasttext.train_supervised(
        input=str(train_path),
        loss="ova",
        epoch=args.epoch,
        lr=args.lr,
        wordNgrams=args.word_ngrams,
        dim=args.dim,
        minCount=args.min_count,
        verbose=2,
    )

    metrics_before_quantize = evaluate_multilabel_fasttext(model, valid_path, args.threshold)
    model.quantize(input=str(train_path), retrain=False, qnorm=True, cutoff=10000)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    model.save_model(str(out_path))
    metrics = evaluate_multilabel_fasttext(model, valid_path, args.threshold)

    meta = {
        "createdAt": datetime.now(timezone.utc).isoformat(),
        "model": "location-policy",
        "artifact": str(out_path),
        "train": str(train_path),
        "valid": str(valid_path),
        "training": {
            "loss": "ova",
            "epoch": args.epoch,
            "lr": args.lr,
            "wordNgrams": args.word_ngrams,
            "dim": args.dim,
            "minCount": args.min_count,
            "threshold": args.threshold,
        },
        "metricsBeforeQuantize": metrics_before_quantize,
        "metrics": metrics,
    }
    write_json(meta_path, meta)
    print(meta_path.read_text(encoding="utf-8"), end="")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
