from __future__ import annotations

import argparse
import json
import random
import re
from collections import defaultdict
from pathlib import Path

from fasttext_utils import load_jsonl

DEFAULT_SEED = 42
DEFAULT_VALID_RATIO = 0.2

ROLE_VARIANTS = [
    "Golang backend engineer",
    "Go backend developer",
    "Junior Golang developer",
    "Go fresher engineer",
    "Backend Go intern",
    "Blockchain infrastructure engineer with Golang",
    "Cloud platform Go engineer",
    "Software engineer working with Go",
]

COMPANY_CONTEXTS = [
    "product team",
    "fintech startup",
    "cloud infrastructure team",
    "blockchain company",
    "SaaS platform",
    "engineering team",
]


def make_sample(labels: list[str], text: str, split: str) -> dict:
    return {
        "labels": labels,
        "text": text,
        "split": split,
        "source": "synthetic",
    }


def expand_templates(
    labels: list[str],
    templates: list[str],
    locations: list[str],
    split: str,
    limit: int,
) -> list[dict]:
    samples: list[dict] = []
    for template in templates:
        for role in ROLE_VARIANTS:
            for context in COMPANY_CONTEXTS:
                for location in locations:
                    samples.append(make_sample(labels, template.format(role=role, context=context, location=location), split))
                    if len(samples) >= limit:
                        return samples
    return samples


def generated_samples() -> list[dict]:
    samples: list[dict] = []

    # ------------------------------------------------------------------ REMOTE
    remote_train_locations = [
        "Remote", "WFH", "work from home", "lam viec tu xa", "tu xa 100%",
        "fully remote", "remote within Vietnam", "online full-time",
        "làm việc tại nhà", "không cần lên công ty", "khong can len van phong",
        "làm ở đâu cũng được", "bất cứ đâu", "lam o dau cung duoc", "wfh 100%",
    ]
    remote_valid_locations = [
        "distributed team", "work remotely", "no office requirement", "async remote team",
    ]
    remote_templates = [
        "Hiring {role} for our {context}. Location: {location}. Send CV.",
        "Open {role} role in {context}; {location}; full-time.",
        "Can tuyen {role} cho {context}, hinh thuc {location}, inbox JD.",
        "{context} needs {role}. Candidates can do {location}.",
    ]
    samples += expand_templates(["allow_remote"], remote_templates, remote_train_locations, "train", 64)
    samples += expand_templates(["allow_remote"], remote_templates, remote_valid_locations, "valid", 20)

    # ------------------------------------------------------------------ GLOBAL
    global_train_locations = [
        "Remote Worldwide", "global team", "worldwide applicants", "international candidates",
        "from anywhere", "anywhere in the world", "APAC remote", "EMEA friendly",
    ]
    global_valid_locations = [
        "global distributed engineering team", "international remote-friendly team",
        "world-wide team", "anywhere timezone is okay",
    ]
    global_templates = [
        "Hiring {role} for {context}. {location}.",
        "{role} opening: {location}, full-time, competitive salary.",
        "{context} is recruiting {role}; location is {location}.",
    ]
    samples += expand_templates(["allow_global"], global_templates, global_train_locations, "train", 56)
    samples += expand_templates(["allow_global"], global_templates, global_valid_locations, "valid", 16)

    # ------------------------------------------------------------------ HCM
    hcm_train_locations = [
        "Ho Chi Minh", "HCM", "TPHCM", "Sai Gon", "Saigon", "HCMC",
        "Hồ Chí Minh", "TP.HCM", "Sài Gòn", "District 1", "Quan 1", "Q1",
        "Quận 1", "Quận 3", "District 7", "Quan 3", "Quận 7",
        "Binh Thanh", "Bình Thạnh", "Thu Duc", "Thủ Đức", "Phu Nhuan", "Phú Nhuận",
    ]
    hcm_valid_locations = [
        "van phong thanh pho Ho Chi Minh", "onsite Quan 5", "office in Q8",
        "hybrid at District 2", "Lam viec tai Sai Gon",
    ]
    hcm_templates = [
        "Tuyen {role} cho {context}. Dia diem: {location}.",
        "Hiring {role}, based in {location}, for our {context}.",
        "{context} can {role}, lam viec tai {location}, apply now.",
        "Open {role} position, hybrid in {location}.",
    ]
    samples += expand_templates(["allow_hcm"], hcm_templates, hcm_train_locations, "train", 90)
    samples += expand_templates(["allow_hcm"], hcm_templates, hcm_valid_locations, "valid", 24)

    # ------------------------------------------------------------------ CAN THO
    cantho_train_locations = [
        "Can Tho", "Cần Thơ", "Ninh Kieu Can Tho", "Cai Rang Can Tho",
        "Ninh Kiều", "Cái Răng", "van phong Can Tho", "Cantho office",
        "văn phòng Cần Thơ",
    ]
    cantho_valid_locations = [
        "lam viec tai Cần Thơ", "onsite Ninh Kieu", "Can Tho city office",
        "mien Tay office in Can Tho",
    ]
    cantho_templates = [
        "Job opening: {role}, location {location}, {context}.",
        "Tuyen {role} tai {location}, phuc loi tot.",
        "{context} hiring {role}; work location: {location}.",
    ]
    samples += expand_templates(["allow_cantho"], cantho_templates, cantho_train_locations, "train", 48)
    samples += expand_templates(["allow_cantho"], cantho_templates, cantho_valid_locations, "valid", 14)

    # ------------------------------------------------------------------ OTHER_ONLY
    # Vietnam cities not covered (Da Nang, Hue, Hai Phong, etc.) + former Hanoi + world cities
    other_templates = [
        "Hiring {role}; location: {location}; {context}.",
        "{context} is recruiting {role}. Work arrangement: {location}.",
        "Open {role} role, {location}, apply with resume.",
        "Candidates must be based in {location} to apply for this {role} role.",
        "Work location: {location}. {context} is looking for a {role}.",
        "Onsite at {location}. {context} hiring {role}.",
        "{role} position based in {location}. No relocation support.",
        "Only candidates in {location} will be considered for this {role} opening.",
    ]

    # Vietnam non-covered cities
    vn_other_train = [
        "Da Nang", "Da Nang office only", "Hai Phong", "Hue", "Nha Trang",
        "Vung Tau", "Da Lat", "Quy Nhon", "Ha Noi", "Hanoi", "HN office",
        "Đà Nẵng", "Hải Phòng", "Huế", "Vũng Tàu", "Đà Lạt", "Quy Nhơn", "Hà Nội",
        "onsite Hanoi", "Hanoi only", "Ha Noi fulltime", "Cau Giay Ha Noi",
        "Ba Dinh Hanoi", "chi nhan ung vien Ha Noi", "chỉ nhận ứng viên Hà Nội",
        "Quận Cầu Giấy", "Cầu Giấy",
    ]
    vn_other_valid = [
        "Da Nang office", "Hanoi office", "HN candidates only",
        "Hai Phong van phong", "lam viec tai Da Nang",
    ]

    # USA cities and states
    usa_train = [
        "New York City", "New York NY", "San Francisco Bay Area", "San Francisco CA",
        "Seattle Washington", "Seattle WA", "Austin Texas", "Austin TX",
        "Boston Massachusetts", "Boston MA", "Chicago Illinois", "Chicago IL",
        "Los Angeles California", "Los Angeles CA", "Denver Colorado",
        "Atlanta Georgia", "Miami Florida", "Washington DC", "Portland Oregon",
        "Nashville Tennessee", "Phoenix Arizona", "San Diego California",
        "Minneapolis Minnesota", "Pittsburgh Pennsylvania", "Raleigh North Carolina",
        "US-based candidates only", "United States only", "USA office required",
        "must be based in the US", "Remote within US only", "Remote from US",
        "Remote anywhere in the US", "Remote in North America",
    ]
    usa_valid = [
        "Houston Texas", "Detroit Michigan", "Kansas City Missouri",
        "Salt Lake City Utah", "Indianapolis Indiana", "US candidates only",
    ]

    # Europe
    eu_train = [
        "London hybrid", "London UK", "Paris France", "Berlin Germany",
        "Amsterdam Netherlands", "Barcelona Spain", "Madrid Spain",
        "Dublin Ireland", "Stockholm Sweden", "Zurich Switzerland",
        "Munich Germany", "Warsaw Poland", "Lisbon Portugal",
        "Copenhagen Denmark", "Brussels Belgium", "Vienna Austria",
        "Helsinki Finland", "Prague Czech Republic", "Rome Italy",
        "Milan Italy", "EU-based candidates", "UK-based only", "Europe only",
        "Krakow Poland", "Rotterdam Netherlands", "Frankfurt Germany",
        "Remote in Europe timezone", "Remote within EU", "UK remote",
    ]
    eu_valid = [
        "Edinburgh Scotland", "Lyon France", "Hamburg Germany",
        "Gothenburg Sweden", "Tallinn Estonia", "Budapest Hungary",
    ]

    # Asia Pacific (non-Vietnam)
    apac_train = [
        "Singapore onsite only", "Singapore office", "Bangkok Thailand",
        "Kuala Lumpur Malaysia", "KL office", "Jakarta Indonesia",
        "Manila Philippines", "Tokyo Japan", "Osaka Japan",
        "Seoul South Korea", "Beijing China", "Shanghai China",
        "Shenzhen China", "Hong Kong", "Taipei Taiwan",
        "Mumbai India", "Bangalore India", "New Delhi India",
        "Hyderabad India", "Chennai India", "Pune India",
        "Sydney Australia", "Melbourne Australia", "Brisbane Australia",
        "Auckland New Zealand", "Perth Australia",
    ]
    apac_valid = [
        "Nagoya Japan", "Chengdu China", "Colombo Sri Lanka",
        "Dhaka Bangladesh", "Ho Chi Minh City Japan office",
        "Adelaide Australia", "Wellington New Zealand",
    ]

    # Middle East & Africa
    mena_train = [
        "Dubai UAE", "Abu Dhabi UAE", "Riyadh Saudi Arabia",
        "Doha Qatar", "Kuwait City", "Amman Jordan",
        "Lagos Nigeria", "Nairobi Kenya", "Cape Town South Africa",
        "Johannesburg South Africa", "Cairo Egypt", "Casablanca Morocco",
    ]
    mena_valid = [
        "Tel Aviv Israel", "Beirut Lebanon", "Accra Ghana",
        "Kampala Uganda", "Dubai onsite only",
    ]

    # Canada & Latin America
    latam_train = [
        "Toronto Canada", "Vancouver Canada", "Montreal Canada",
        "Calgary Canada", "Ottawa Canada",
        "São Paulo Brazil", "Mexico City Mexico",
        "Buenos Aires Argentina", "Bogotá Colombia",
        "Santiago Chile", "Lima Peru",
    ]
    latam_valid = [
        "Guadalajara Mexico", "Medellín Colombia", "Montevideo Uruguay",
        "Edmonton Canada", "Quebec Canada",
    ]

    # Generic overseas patterns
    generic_other_train = [
        "overseas office", "abroad required", "relocation required",
        "international office location", "outside Vietnam", "non-Vietnam location",
        "must relocate", "onsite abroad", "office outside Vietnam",
    ]
    generic_other_valid = [
        "candidates must relocate", "non-local office", "foreign office required",
    ]

    # Combine all train and valid, cap at reasonable limits per subgroup
    all_other_train = (
        vn_other_train + usa_train + eu_train + apac_train + mena_train
        + latam_train + generic_other_train
    )
    all_other_valid = (
        vn_other_valid + usa_valid + eu_valid + apac_valid + mena_valid
        + latam_valid + generic_other_valid
    )

    samples += expand_templates(["other_only"], other_templates, all_other_train, "train", 300)
    samples += expand_templates(["other_only"], other_templates, all_other_valid, "valid", 70)

    # ------------------------------------------------------------------ UNKNOWN
    unknown_templates_train = [
        "Hiring {role} for {context}. Competitive salary. Comment JOBS for details.",
        "{context} needs {role}. Send resume to receive JD.",
        "Open position for {role}. Kubernetes and distributed systems depth required.",
        "Can tuyen {role}, luong tot, inbox de nhan JD.",
    ]
    unknown_templates_valid = [
        "We are looking for {role}. Contact recruiter for more information.",
        "Dang can {role}, phuc loi tot, gui CV de trao doi.",
        "{context} has a new {role} opening, details shared after screening.",
    ]
    samples += expand_templates(["unknown_location"], unknown_templates_train, [""], "train", 48)
    samples += expand_templates(["unknown_location"], unknown_templates_valid, [""], "valid", 14)

    # ------------------------------------------------------------------ DENY REMOTE
    deny_remote_train = [
        ("HCM onsite, remote not available", ["allow_hcm", "deny_remote"]),
        ("Ho Chi Minh office only, no remote", ["allow_hcm", "deny_remote"]),
        ("Quan 1 fulltime tai van phong, remote chua open", ["allow_hcm", "deny_remote"]),
        ("Can Tho onsite, khong ho tro remote", ["allow_cantho", "deny_remote"]),
        ("Singapore office only, remote not supported", ["other_only", "deny_remote"]),
        ("Da Nang onsite, remote chua co", ["other_only", "deny_remote"]),
        ("Hanoi office only, no WFH", ["other_only", "deny_remote"]),
        ("New York office required, no remote", ["other_only", "deny_remote"]),
        ("London onsite fulltime, no WFH allowed", ["other_only", "deny_remote"]),
    ]
    deny_remote_valid = [
        ("Remote khong ho tro, can ung vien den van phong HCM", ["allow_hcm", "deny_remote"]),
        ("Only District 1 candidates, remote candidates are not open now", ["allow_hcm", "deny_remote"]),
        ("Can Tho office role, WFH is unavailable", ["allow_cantho", "deny_remote"]),
        ("Singapore based only, remote unavailable", ["other_only", "deny_remote"]),
        ("Ha Noi onsite fulltime, khong remote", ["other_only", "deny_remote"]),
    ]
    deny_templates = [
        "Hiring {role} for {context}. {location}.",
        "{context} recruiting {role}; {location}.",
        "Tuyen {role}. {location}. Gui CV neu phu hop.",
    ]
    for location, labels in deny_remote_train:
        samples += expand_templates(labels, deny_templates, [location], "train", len(samples) + 8)[-8:]
    for location, labels in deny_remote_valid:
        samples += expand_templates(labels, deny_templates, [location], "valid", len(samples) + 3)[-3:]

    # ------------------------------------------------------------------ NEGATED HANOI (→ allow_hcm)
    negated_hanoi_train = [
        "Lam viec tai Ho Chi Minh, khong lam viec tai Ha Noi",
        "HCM office, not hiring in Hanoi",
        "Sai Gon only, Ha Noi chua co headcount",
        "TPHCM role; please note this is not a Hanoi position",
    ]
    negated_hanoi_valid = [
        "Ho Chi Minh based role, khong tuyen Ha Noi",
        "Quan 1 office only, not for HN candidates",
    ]
    for location in negated_hanoi_train:
        samples += expand_templates(["allow_hcm"], deny_templates, [location], "train", len(samples) + 8)[-8:]
    for location in negated_hanoi_valid:
        samples += expand_templates(["allow_hcm"], deny_templates, [location], "valid", len(samples) + 4)[-4:]

    # ------------------------------------------------------------------ MIXED REMOTE
    mixed_remote_train = [
        ("HCM hybrid or remote within Vietnam", ["allow_hcm", "allow_remote"]),
        ("Can Tho candidates preferred, remote also ok", ["allow_cantho", "allow_remote"]),
        ("Hanoi or remote accepted", ["allow_remote", "other_only"]),
        ("Remote worldwide for APAC candidates", ["allow_remote", "allow_global"]),
    ]
    mixed_remote_valid = [
        ("Ho Chi Minh office or full remote", ["allow_hcm", "allow_remote"]),
        ("Can Tho onsite plus remote option", ["allow_cantho", "allow_remote"]),
        ("Global remote team", ["allow_remote", "allow_global"]),
    ]
    for location, labels in mixed_remote_train:
        samples += expand_templates(labels, remote_templates, [location], "train", len(samples) + 8)[-8:]
    for location, labels in mixed_remote_valid:
        samples += expand_templates(labels, remote_templates, [location], "valid", len(samples) + 4)[-4:]

    # ------------------------------------------------------------------ HARD UNKNOWN
    hard_unknown_train = [
        "Hiring {role} for {context}. Full time. Send resume to receive JD.",
        "Need {role} with Kubernetes experience. Competitive salary. Comment JOBS for contact details.",
        "We are looking for {role}. Contact recruiter for more information.",
        "Open {role} position at {context}. Interview process starts this week.",
        "Dang can {role}, luong tot, gui CV de trao doi them.",
        "{context} has a new {role} opening. Location will be shared after screening.",
        "Recruiting {role}. Benefits, salary and team details available by inbox.",
        "Can gap {role}. Full-time job, JD gui rieng cho ung vien phu hop.",
    ]
    hard_unknown_valid = [
        "{context} hiring {role}. Comment JOBS to get contact details.",
        "Can tuyen {role}, full time, gui resume de nhan thong tin.",
        "Looking for {role}; compensation is competitive; details via DM.",
        "New opening for {role}. Recruiter will share JD after first contact.",
    ]
    for template in hard_unknown_train:
        samples += expand_templates(["unknown_location"], [template], [""], "train", len(samples) + 10)[-10:]
    for template in hard_unknown_valid:
        samples += expand_templates(["unknown_location"], [template], [""], "valid", len(samples) + 4)[-4:]

    # ------------------------------------------------------------------ HARD DENY
    hard_deny_train = [
        ("Remote not supported. Candidates must be based in Singapore.", ["other_only", "deny_remote"]),
        ("Remote unavailable. Applicants need to work from Singapore office.", ["other_only", "deny_remote"]),
        ("WFH is unavailable; work from Can Tho office.", ["allow_cantho", "deny_remote"]),
        ("Can Tho office role, WFH is unavailable.", ["allow_cantho", "deny_remote"]),
        ("HCM office role, remote is unavailable.", ["allow_hcm", "deny_remote"]),
        ("HCM onsite fulltime, khong co remote.", ["allow_hcm", "deny_remote"]),
        ("Ha Noi onsite fulltime, khong remote.", ["other_only", "deny_remote"]),
        ("HN office only, WFH is unavailable.", ["other_only", "deny_remote"]),
        ("New York office, no remote arrangement.", ["other_only", "deny_remote"]),
        ("London fulltime onsite, remote chua ho tro.", ["other_only", "deny_remote"]),
    ]
    hard_deny_valid = [
        ("Singapore office required, no work from home.", ["other_only", "deny_remote"]),
        ("Can Tho onsite only, remote not offered.", ["allow_cantho", "deny_remote"]),
        ("Ho Chi Minh office only, WFH chua ho tro.", ["allow_hcm", "deny_remote"]),
        ("Berlin office required, no remote arrangement.", ["other_only", "deny_remote"]),
    ]
    for location, labels in hard_deny_train:
        samples += expand_templates(labels, deny_templates, [location], "train", len(samples) + 10)[-10:]
    for location, labels in hard_deny_valid:
        samples += expand_templates(labels, deny_templates, [location], "valid", len(samples) + 4)[-4:]

    # ------------------------------------------------------------------ REALISTIC LONG JD SHAPES
    long_job_samples = [
        (
            ["allow_hcm"],
            """
            [Q7 - HCM] CloudTeam Co.,LTD tuyển dụng Backend Developer.
            Mô tả công việc: phát triển backend service bằng Go, tối ưu API nội bộ, làm việc với CI/CD.
            Yêu cầu: Go, REST API, SQL, giao tiếp tiếng Anh tốt.
            Quyền lợi: lương tháng 13, thưởng hiệu suất, môi trường chuyên nghiệp.
            Địa điểm làm việc: Quận 7, Thành phố Hồ Chí Minh, Việt Nam.
            Ứng viên quan tâm gửi CV qua email recruitment@cloudteam.vn.
            """,
        ),
        (
            ["allow_hcm"],
            """
            BACK-END DEVELOPER (GOLANG) - GAME GLOBAL.
            Salary: 1,000 - 1,800 USD/month. Location: Quận 3, TP.HCM.
            Responsibilities: build and optimize high performance game backend, develop RESTful APIs,
            maintain observability, collaborate with frontend and product teams.
            Requirements: Golang, MySQL or PostgreSQL, Redis, Git, Docker.
            Working time: Monday to Friday, office in District 3, Ho Chi Minh City.
            """,
        ),
        (
            ["allow_cantho"],
            """
            Tuyển Go Backend Junior cho team sản phẩm tại Cần Thơ.
            Công việc: xây dựng API, tích hợp PostgreSQL, viết unit test, phối hợp QA.
            Địa điểm: văn phòng Ninh Kiều, Cần Thơ. Có hỗ trợ hybrid sau thử việc.
            Ứng viên ở miền Tây hoặc có thể làm việc tại Cần Thơ được ưu tiên.
            """,
        ),
        (
            ["allow_remote"],
            """
            We are hiring a Junior Golang Developer for a remote product team.
            Responsibilities include building APIs, maintaining background workers, and improving observability.
            This is a fully remote role within Vietnam; no office attendance is required.
            Send your CV with current location, expected salary, and earliest start date.
            """,
        ),
        (
            ["allow_remote", "allow_global"],
            """
            Hiring: Golang Backend Engineer for a global remote Web3 infrastructure team.
            Work from anywhere, async-first workflow, overlap with APAC or EU is helpful.
            Tech stack: Go, PostgreSQL, Kubernetes, Terraform, AWS.
            Full-time contractor role, worldwide applicants welcome.
            """,
        ),
        (
            ["allow_remote", "allow_global"],
            """
            Hiring: Senior Golang Developer - Veretin Recruitment.
            Remote (Global) | Full-time | Web3/Blockchain | $7000-$8500/month.
            The company is hiring a Senior Golang Developer with Web3 expertise.
            Role highlights: distributed global engineering team, async communication,
            no office requirement, worldwide candidates accepted.
            """,
        ),
        (
            ["allow_remote", "allow_global"],
            """
            Senior Golang Developer (Web3) - Remote Global.
            Full-time backend engineering role building blockchain infrastructure in Go.
            Location: Remote (Global). Candidates can work from anywhere and do not need
            to be based in a specific country or city.
            """,
        ),
        (
            ["allow_remote"],
            """
            Senior Software Engineer, Data Products at Chainlink Labs.
            Senior, full-time, remote. Crypto, DeFi, Web3, Golang, Solidity, TypeScript,
            Rust, Postgres, Terraform and AWS. This is a remote role with no stated office
            city requirement in the post.
            """,
        ),
        (
            ["other_only"],
            """
            Bizoforce Hiring - Golang Backend Developer (Microservices, API).
            Location: Pune, India. The company is looking for a skilled Golang Backend Developer
            with strong expertise in Go, microservices, REST APIs, backend architecture, and scalable systems.
            This role is hybrid from Pune office and requires India-based candidates.
            """,
        ),
        (
            ["other_only"],
            """
            Software Engineer - Backend Platform.
            Hybrid (Boston, Massachusetts, USA). Build internal services with Golang, Python and Kubernetes.
            Candidates must be able to work from the Boston office several days per week.
            US-based applicants only. Competitive salary and equity.
            """,
        ),
        (
            ["other_only"],
            """
            We are hiring a Golang Developer with Scala, Kubernetes and distributed systems.
            Pune / Chennai (Hybrid). Experience: 7+ years.
            The team requires candidates to be based in Pune or Chennai and attend office regularly.
            Send CV to careers@techmantraglobal.com.
            """,
        ),
        (
            ["other_only", "deny_remote"],
            """
            Golang Backend Engineer - Singapore office.
            Remote is not supported for this role. Applicants must work onsite from the Singapore office.
            Responsibilities include API development, performance tuning and production support.
            """,
        ),
        (
            ["allow_hcm", "deny_remote"],
            """
            Golang Developer - Ho Chi Minh office only.
            Địa điểm làm việc: Quận 1, TP.HCM. Remote/WFH chưa hỗ trợ.
            Công việc: phát triển backend service, tối ưu REST API, làm việc với Docker và PostgreSQL.
            """,
        ),
        (
            ["unknown_location"],
            """
            We are looking for a Golang Backend Developer to join a product engineering team.
            Responsibilities: build APIs, write tests, improve system reliability, and collaborate with product managers.
            Salary and benefits are competitive. Location will be shared after the first screening call.
            """,
        ),
        (
            ["unknown_location"],
            """
            Cần tuyển Go backend fresher, lương tốt, được mentor bởi senior engineer.
            Công việc liên quan tới REST API, PostgreSQL, Git và Docker.
            Ứng viên gửi CV để nhận JD chi tiết; hình thức làm việc sẽ trao đổi sau.
            """,
        ),
        (
            ["unknown_location"],
            """
            Có đọc comment thì nhớ đọc cho kỹ bạn ạ.
            Về Golang, tôi nói thị trường Việt Nam. Bạn research xem thị phần job Golang ở Việt Nam
            trong 3 năm qua như thế nào và bao nhiêu trong số đó cho level Junior/fresher.
            Đây là thảo luận thị trường, không có địa điểm tuyển dụng cụ thể.
            """,
        ),
        (
            ["unknown_location"],
            """
            Discussion about Golang jobs in Vietnam and TypeScript frontend trends.
            The post talks about market demand, junior/fresher opportunities and hiring trends,
            but it does not announce a concrete role or specify a work location.
            """,
        ),
        (
            ["other_only"],
            """
            Interested in Senior/Middle Golang Engineer opening.
            Backend/SRE engineer with Go, Kubernetes and GCP, 2+ years experience.
            Location preference: remote from India. Happy to share resume over email.
            """,
        ),
        (
            ["other_only"],
            """
            Candidate interested in a Senior Golang Developer opening.
            Backend/SRE profile with Go, Kubernetes and GCP. Wants remote from India.
            The location signal is India-only remote, not Vietnam/global remote.
            """,
        ),
    ]
    for labels, text in long_job_samples:
        samples.append(make_sample(labels, text, "train"))

    return samples


def normalize_training_text(text: str) -> str:
    return re.sub(r"\s+", " ", (text or "").replace("\r", " ").replace("\n", " ")).strip()


def fasttext_line(labels: list[str], text: str) -> str:
    label_part = " ".join(f"__label__{label}" for label in labels)
    return f"{label_part} {normalize_training_text(text)}"


def split_samples(samples: list[dict], seed: int, valid_ratio: float) -> tuple[list[dict], list[dict]]:
    rng = random.Random(seed)
    explicit_train = [sample for sample in samples if sample.get("split") == "train"]
    explicit_valid = [sample for sample in samples if sample.get("split") == "valid"]
    remaining = [sample for sample in samples if sample.get("split") not in {"train", "valid"}]
    grouped: dict[str, list[dict]] = defaultdict(list)
    for sample in remaining:
        labels = sample.get("labels") or []
        primary = labels[0] if labels else "unknown_location"
        grouped[primary].append(sample)

    train: list[dict] = explicit_train[:]
    valid: list[dict] = explicit_valid[:]
    for primary in sorted(grouped):
        group = grouped[primary][:]
        rng.shuffle(group)
        valid_count = max(1, round(len(group) * valid_ratio)) if len(group) > 1 else 0
        valid.extend(group[:valid_count])
        train.extend(group[valid_count:])

    rng.shuffle(train)
    rng.shuffle(valid)
    return train, valid


def count_labels(samples: list[dict]) -> dict[str, int]:
    counts: dict[str, int] = defaultdict(int)
    for sample in samples:
        for label in sample.get("labels", []):
            counts[label] += 1
    return dict(sorted(counts.items()))


def dedupe_samples(samples: list[dict]) -> list[dict]:
    unique: dict[str, dict] = {}
    for sample in samples:
        text = normalize_training_text(sample.get("text", ""))
        labels = sample.get("labels") or []
        if text in unique:
            existing_labels = unique[text].get("labels") or []
            if set(existing_labels) != set(labels):
                raise ValueError(f"Conflicting duplicate sample text: {text}")
            continue
        unique[text] = sample
    return list(unique.values())


def load_observation_samples(path: Path) -> list[dict]:
    samples: list[dict] = []
    for row in load_jsonl(path):
        labels = row.get("labels") or []
        text = normalize_training_text(row.get("text", ""))
        if not labels or not text:
            continue
        samples.append(
            {
                "labels": labels,
                "text": text,
                "split": row.get("split", ""),
                "source": row.get("source", path.stem),
                "url": row.get("url", ""),
            }
        )
    return samples


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    parser = argparse.ArgumentParser(description="Build FastText train/valid files for the location-policy model.")
    parser.add_argument("--source", default=str(root / "data" / "location_policy_seeds.json"))
    parser.add_argument(
        "--observations",
        action="append",
        default=[str(root / "data" / "location_policy_groq_observations.jsonl")],
        help="Optional JSONL files with real labeled location-policy observations.",
    )
    parser.add_argument("--out-dir", default=str(root / "build" / "location-policy"))
    parser.add_argument("--seed", type=int, default=DEFAULT_SEED)
    parser.add_argument("--valid-ratio", type=float, default=DEFAULT_VALID_RATIO)
    args = parser.parse_args()

    source_path = Path(args.source)
    out_dir = Path(args.out_dir)
    payload = json.loads(source_path.read_text(encoding="utf-8"))
    known_labels = set(payload.get("labels", []))
    observation_samples: list[dict] = []
    for observation_path in args.observations or []:
        observation_samples.extend(load_observation_samples(Path(observation_path)))
    samples = dedupe_samples(payload.get("samples", []) + observation_samples + generated_samples())
    if not samples:
        raise ValueError("No samples found in location-policy seed file")

    seen_texts: set[str] = set()
    for i, sample in enumerate(samples):
        labels = sample.get("labels")
        text = normalize_training_text(sample.get("text", ""))
        if not labels or not text:
            raise ValueError(f"Sample {i} must include non-empty labels and text")
        unknown = set(labels) - known_labels
        if unknown:
            raise ValueError(f"Sample {i} has unknown labels: {sorted(unknown)}")
        if text in seen_texts:
            raise ValueError(f"Duplicate sample text: {text}")
        seen_texts.add(text)

    train, valid = split_samples(samples, args.seed, args.valid_ratio)
    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "train.txt").write_text("\n".join(fasttext_line(s["labels"], s["text"]) for s in train) + "\n", encoding="utf-8")
    (out_dir / "valid.txt").write_text("\n".join(fasttext_line(s["labels"], s["text"]) for s in valid) + "\n", encoding="utf-8")

    summary = {
        "seed": args.seed,
        "valid_ratio": args.valid_ratio,
        "total_samples": len(samples),
        "train_samples": len(train),
        "valid_samples": len(valid),
        "train_label_counts": count_labels(train),
        "valid_label_counts": count_labels(valid),
    }
    (out_dir / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(json.dumps(summary, indent=2, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
