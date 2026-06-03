#!/usr/bin/env python3
"""Quick test runner for the location-policy model."""
from __future__ import annotations
import json, os, sys

os.environ["LOCATION_POLICY_MODEL"] = os.path.join(
    os.path.dirname(__file__), "..", "..", "scrapers", "js", "models", "location-policy.ftz"
)
sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "..", "scrapers", "js", "python"))

from location_policy_predict import classify_text  # type: ignore

CASES = [
    # --- EDGE CASES: HANOI vs HO CHI MINH ---
    ("Lam viec tai Ha Noi, chi nhan ung vien HN.", "reject"),
    ("Công ty ở Hà Nội, tuyển dụng Go Developer", "reject"),
    ("Ứng viên sống tại Hà Nội, làm việc ở quận Cầu Giấy.", "reject"),
    ("Ho Chi Minh office, but we need someone from Hanoi.", "allow"), # trick case: might be classified as HCM or unknown, but shouldn't outright reject if HCM is mentioned as primary
    ("Lam viec tai Ho Chi Minh, khong lam viec tai Ha Noi.", "allow"), # Negated Hanoi
    ("Hanoi candidates only, relocation to Ho Chi Minh sponsored.", "allow"), # Should allow because relocation to HCM

    # --- EDGE CASES: REMOTE TRICKS ---
    ("WFH 100%, async team, Golang engineer role.", "allow"),
    ("Tuyen Go backend fresher lam viec tu xa, remote within Vietnam", "allow"),
    ("Remote ok if you are in Vietnam.", "allow"),
    ("Khong can len cong ty, lam viec tai nha 100%.", "allow"),
    ("Remote within US only.", "reject"),
    ("Remote from anywhere in the US or Canada.", "reject"),
    ("Remote in Europe timezone.", "reject"),
    ("Global remote team, anywhere in the world.", "allow"),
    ("Work from anywhere.", "allow"),

    # --- EDGE CASES: OTHER CITIES IN VIETNAM ---
    ("Đà Nẵng office only, remote chưa có.", "reject"),
    ("Tuyển dụng tại Đà Nẵng, Hải Phòng, Huế.", "reject"),
    ("Việc làm tại Nha Trang, Cần Thơ thì có.", "allow"), # Cần Thơ -> allow
    ("Làm việc tại Cần Thơ, văn phòng Ninh Kiều.", "allow"),
    ("Việc làm tại Vũng Tàu, thỉnh thoảng lên Sài Gòn.", "reject"), # Tricky: mentions Saigon but based in Vung Tau

    # --- EDGE CASES: INTERNATIONAL ---
    ("Singapore office only.", "reject"),
    ("Relocate to Bangkok, Thailand.", "reject"),
    ("Japan onsite, Tokyo office.", "reject"),
    ("Must be based in the UK.", "reject"),
    ("EU-based candidates only, hybrid Paris or Berlin.", "reject"),
    ("Dubai UAE office, relocation required.", "reject"),
    ("New York office required for this Go role.", "reject"),
    ("Hybrid (Boston, Massachusetts, USA).", "reject"),

    # --- EDGE CASES: AMBIGUOUS / NO LOCATION ---
    ("Can tuyen Golang junior, luong tot, inbox de nhan JD.", "unknown"),
    ("Open Go backend role, competitive salary, send CV.", "unknown"),
    ("Hiring a backend engineer. Must know Kubernetes.", "unknown"),
    ("We are looking for a Go developer.", "unknown"),
    ("Mức lương lên đến $2000, ứng tuyển ngay.", "unknown"),

    # --- EDGE CASES: MIXED/CONDITIONAL ---
    ("HCM hybrid, remote 2 days per week.", "allow"),
    ("Hanoi or remote accepted.", "allow"),
    ("Lam viec tai Ho Chi Minh, tuyen Go backend.", "allow"),
    ("Open Go position, HCMC District 1 office.", "allow"),
    ("Can Tho office, tuyen Go fresher.", "allow"),
    ("Tuyen Go intern, hybrid Sai Gon, inbox CV.", "allow"),
]

def run():
    ok = 0
    print(f"\n{'INPUT':<58} {'EXP':<8} {'GOT':<8} {'DISPLAY':<12} STATUS")
    print("-" * 105)
    for text, expected in CASES:
        r = classify_text(text)
        got = r["decision"]
        disp = r["display"]
        status = "✅ OK" if got == expected else "❌ FAIL"
        if got == expected:
            ok += 1
        short = text[:55] + "..." if len(text) > 58 else text
        print(f"{short:<58} {expected:<8} {got:<8} {disp:<12} {status}")
    total = len(CASES)
    print(f"\n{'='*105}")
    print(f"Result: {ok}/{total} correct ({ok * 100 // total}%)")

if __name__ == "__main__":
    run()
