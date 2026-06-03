from __future__ import annotations

import argparse
import json
from pathlib import Path

import fasttext

from fasttext_utils import evaluate_multilabel_fasttext


def main() -> int:
    parser = argparse.ArgumentParser(description="Evaluate a trained location-policy FastText model.")
    parser.add_argument("--model", required=True)
    parser.add_argument("--valid", required=True)
    parser.add_argument("--threshold", type=float, default=0.5)
    args = parser.parse_args()

    model = fasttext.load_model(str(Path(args.model)))
    metrics = evaluate_multilabel_fasttext(model, Path(args.valid), args.threshold)
    print(json.dumps(metrics, indent=2, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
