const LEVELS = [
  { rank: 0, code: "intern", label: "Intern" },
  { rank: 1, code: "fresher", label: "Fresher" },
  { rank: 2, code: "junior", label: "Junior" },
  { rank: 3, code: "mid", label: "Mid" },
  { rank: 4, code: "senior", label: "Senior" },
  { rank: 5, code: "lead", label: "Lead" },
  { rank: 6, code: "manager", label: "Manager" },
];

const ALL_RANKS = LEVELS.map((level) => level.rank);

const PRESETS = [
  { label: "Tất cả level", ranks: ALL_RANKS },
  { label: "Entry-level", ranks: [0, 1, 2] },
  { label: "Junior-Mid", ranks: [2, 3] },
  { label: "Mid+", ranks: [3, 4, 5, 6] },
  { label: "Senior+", ranks: [4, 5, 6] },
];

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    if (url.pathname === "/health") {
      return json({ ok: true });
    }

    if (url.pathname !== "/telegram/webhook") {
      return new Response("Not found", { status: 404 });
    }

    if (request.method !== "POST") {
      return new Response("Method not allowed", { status: 405 });
    }

    const expectedSecret = env.TELEGRAM_WEBHOOK_SECRET;
    if (expectedSecret) {
      const actualSecret = request.headers.get("X-Telegram-Bot-Api-Secret-Token");
      if (actualSecret !== expectedSecret) {
        return new Response("Unauthorized", { status: 401 });
      }
    }

    const update = await request.json().catch(() => null);
    if (!update) {
      return new Response("Bad request", { status: 400 });
    }

    await handleUpdate(update, env);
    return json({ ok: true });
  },
};

async function handleUpdate(update, env) {
  if (update.message) {
    await handleMessage(update.message, env);
    return;
  }

  if (update.callback_query) {
    await handleCallback(update.callback_query, env);
  }
}

async function handleMessage(message, env) {
  const chatId = message.chat?.id;
  if (!chatId) return;

  const username = usernameFromMessage(message);
  const user = await upsertUser(env, chatId, username);
  const text = String(message.text || "").trim();

  if (text.startsWith("/start")) {
    await sendOnboarding(env, chatId, username);
    return;
  }

  if (text.startsWith("/levels") || text.startsWith("/preferences")) {
    await sendLevelsMenu(env, chatId, user?.id);
    return;
  }

  if (text.startsWith("/settings") || text.startsWith("/help")) {
    await sendMessage(env, chatId, "Command này đã được gộp lại. Dùng /levels để cấu hình level job muốn nhận.");
    return;
  }

  if (text) {
    await sendMessage(env, chatId, "Mình đã nhận tin nhắn. Dùng /levels để cấu hình level job muốn nhận.");
  }
}

async function handleCallback(callback, env) {
  const from = callback.from;
  const chatId = callback.message?.chat?.id || from?.id;
  if (!chatId) return;

  const username = usernameFromCallback(callback);
  const user = await upsertUser(env, chatId, username);
  const data = String(callback.data || "");

  if (data === "menu:levels") {
    await answerCallback(env, callback.id, "Mở cấu hình level.");
    await sendLevelsMenu(env, chatId, user?.id);
    return;
  }

  if (data.startsWith("set:")) {
    const ranks = parseRanks(data.slice(4));
    if (!ranks.length) {
      await answerCallback(env, callback.id, "Vui lòng chọn ít nhất một level.");
      return;
    }

    const pref = await upsertPreference(env, user.id, ranks);
    await answerCallback(env, callback.id, "Đã lưu level preference.");
    await sendMessage(env, chatId, `Đã lưu: ${describeRanks(preferenceRanks(pref) || ranks)}.`);
    return;
  }

  if (data.startsWith("custom:")) {
    const ranks = parseRanks(data.slice(7));
    await answerCallback(env, callback.id, "Chọn nhiều level.");
    await sendCustomLevelMenu(env, chatId, ranks);
    return;
  }

  if (data.startsWith("toggle:")) {
    const [, csv, rawRank] = data.split(":");
    const next = toggleRank(parseRanks(csv), Number(rawRank));
    await answerCallback(env, callback.id, "Đã cập nhật lựa chọn.");
    await sendCustomLevelMenu(env, chatId, next);
    return;
  }

  if (data.startsWith("save:")) {
    const ranks = parseRanks(data.slice(5));
    if (!ranks.length) {
      await answerCallback(env, callback.id, "Vui lòng chọn ít nhất một level.");
      return;
    }

    const pref = await upsertPreference(env, user.id, ranks);
    await answerCallback(env, callback.id, "Đã lưu level preference.");
    await sendMessage(env, chatId, `Đã lưu: ${describeRanks(preferenceRanks(pref) || ranks)}.`);
    return;
  }

  await answerCallback(env, callback.id, "Option không hợp lệ.");
}

async function upsertUser(env, telegramId, username) {
  const existing = await supabaseGet(
    env,
    `/rest/v1/users?telegram_id=eq.${encodeURIComponent(telegramId)}&select=id,telegram_id,username&limit=1`,
  );
  if (Array.isArray(existing) && existing[0]?.id) {
    return existing[0];
  }

  const inserted = await supabasePost(env, "/rest/v1/users?select=id,telegram_id,username", {
    telegram_id: telegramId,
    username: username || "",
    master_resume_json: {},
  });

  if (!Array.isArray(inserted) || !inserted[0]?.id) {
    throw new Error("failed to create telegram user");
  }
  return inserted[0];
}

async function getPreference(env, userId) {
  if (!userId) return null;
  const rows = await supabaseGet(
    env,
    `/rest/v1/user_job_preferences?user_id=eq.${encodeURIComponent(userId)}&select=*&limit=1`,
  );
  return Array.isArray(rows) && rows[0] ? rows[0] : null;
}

async function upsertPreference(env, userId, ranks) {
  const normalized = normalizeRanks(ranks);
  const payload = preferencePayload(userId, normalized, true);

  try {
    const rows = await supabasePost(
      env,
      "/rest/v1/user_job_preferences?on_conflict=user_id&select=user_id,min_level_rank,max_level_rank,level_ranks",
      payload,
      "resolution=merge-duplicates,return=representation",
    );

    if (!Array.isArray(rows) || !rows[0]?.user_id) {
      throw new Error("failed to save user job preference");
    }
    return rows[0];
  } catch (error) {
    if (!String(error?.message || error).includes("level_ranks")) {
      throw error;
    }

    const fallbackRows = await supabasePost(
      env,
      "/rest/v1/user_job_preferences?on_conflict=user_id&select=user_id,min_level_rank,max_level_rank",
      preferencePayload(userId, normalized, false),
      "resolution=merge-duplicates,return=representation",
    );

    if (!Array.isArray(fallbackRows) || !fallbackRows[0]?.user_id) {
      throw new Error("failed to save user job preference");
    }
    return fallbackRows[0];
  }
}

async function sendOnboarding(env, chatId, username) {
  await telegram(env, "sendMessage", {
    chat_id: chatId,
    text: onboardingText(username),
    reply_markup: {
      inline_keyboard: [[{ text: "Cấu hình level", callback_data: "menu:levels" }]],
    },
  });
}

async function sendLevelsMenu(env, chatId, userId) {
  const pref = await getPreference(env, userId).catch(() => null);
  const currentRanks = preferenceRanks(pref);
  const current = currentRanks ? describeRanks(currentRanks) : "Tất cả level (mặc định).";

  await telegram(env, "sendMessage", {
    chat_id: chatId,
    text: [
      "Chọn level job bạn muốn nhận.",
      "",
      `Hiện tại: ${current}`,
      "",
      "Bạn có thể chọn một level, một khoảng level phổ biến, hoặc tự tick nhiều level riêng lẻ.",
    ].join("\n"),
    reply_markup: {
      inline_keyboard: levelsKeyboard(currentRanks || ALL_RANKS),
    },
  });
}

async function sendCustomLevelMenu(env, chatId, selectedRanks) {
  const ranks = normalizeRanks(selectedRanks);
  await telegram(env, "sendMessage", {
    chat_id: chatId,
    text: [
      "Tùy chọn nhiều level.",
      "",
      `Đang chọn: ${ranks.length ? describeRanks(ranks) : "chưa chọn level nào"}.`,
    ].join("\n"),
    reply_markup: {
      inline_keyboard: customKeyboard(ranks),
    },
  });
}

async function sendMessage(env, chatId, text) {
  await telegram(env, "sendMessage", {
    chat_id: chatId,
    text,
  });
}

async function answerCallback(env, callbackQueryId, text) {
  await telegram(env, "answerCallbackQuery", {
    callback_query_id: callbackQueryId,
    text,
  });
}

async function telegram(env, method, payload) {
  const response = await fetch(`https://api.telegram.org/bot${env.TELEGRAM_BOT_TOKEN}/${method}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });

  if (!response.ok) {
    throw new Error(`telegram ${method} failed: ${response.status} ${await response.text()}`);
  }

  return response.json();
}

async function supabaseGet(env, path) {
  const response = await fetch(new URL(path, env.SUPABASE_URL), {
    method: "GET",
    headers: supabaseHeaders(env),
  });

  if (!response.ok) {
    throw new Error(`supabase GET failed: ${response.status} ${await response.text()}`);
  }

  return response.json();
}

async function supabasePost(env, path, body, prefer = "return=representation") {
  const response = await fetch(new URL(path, env.SUPABASE_URL), {
    method: "POST",
    headers: {
      ...supabaseHeaders(env),
      Prefer: prefer,
    },
    body: JSON.stringify(body),
  });

  if (!response.ok) {
    throw new Error(`supabase POST failed: ${response.status} ${await response.text()}`);
  }

  return response.json();
}

function supabaseHeaders(env) {
  return {
    apikey: env.SUPABASE_SERVICE_ROLE_KEY,
    Authorization: `Bearer ${env.SUPABASE_SERVICE_ROLE_KEY}`,
    "Content-Type": "application/json",
  };
}

function levelsKeyboard(currentRanks) {
  return [
    ...PRESETS.map((preset) => [
      { text: preset.label, callback_data: `set:${ranksCsv(preset.ranks)}` },
    ]),
    [
      { text: "Intern", callback_data: "set:0" },
      { text: "Fresher", callback_data: "set:1" },
      { text: "Junior", callback_data: "set:2" },
    ],
    [
      { text: "Mid", callback_data: "set:3" },
      { text: "Senior", callback_data: "set:4" },
    ],
    [
      { text: "Lead", callback_data: "set:5" },
      { text: "Manager", callback_data: "set:6" },
    ],
    [{ text: "Tùy chọn nhiều level", callback_data: `custom:${ranksCsv(currentRanks)}` }],
  ];
}

function customKeyboard(selectedRanks) {
  const selected = new Set(selectedRanks);
  const rows = [];
  for (let i = 0; i < LEVELS.length; i += 2) {
    rows.push(
      LEVELS.slice(i, i + 2).map((level) => ({
        text: `${selected.has(level.rank) ? "✓ " : ""}${level.label}`,
        callback_data: `toggle:${ranksCsv(selectedRanks)}:${level.rank}`,
      })),
    );
  }
  rows.push([{ text: "Lưu lựa chọn", callback_data: `save:${ranksCsv(selectedRanks)}` }]);
  rows.push([{ text: "Quay lại preset", callback_data: "menu:levels" }]);
  return rows;
}

function preferencePayload(userId, ranks, includeLevelRanks) {
  const normalized = normalizeRanks(ranks);
  const payload = {
    user_id: userId,
    min_level_rank: normalized[0],
    max_level_rank: isAllRanks(normalized) ? null : normalized[normalized.length - 1],
  };
  if (includeLevelRanks) {
    payload.level_ranks = normalized;
  }
  return payload;
}

function preferenceRanks(pref) {
  if (!pref) return null;
  if (Array.isArray(pref.level_ranks) && pref.level_ranks.length) {
    return normalizeRanks(pref.level_ranks);
  }

  const minRank = nullableNumber(pref.min_level_rank);
  if (minRank === null) return null;
  const maxRank = nullableNumber(pref.max_level_rank);
  return expandRange(minRank, maxRank);
}

function parseRanks(csv) {
  return normalizeRanks(
    String(csv || "")
      .split(",")
      .map((part) => Number(part.trim())),
  );
}

function normalizeRanks(ranks) {
  const valid = new Set(ALL_RANKS);
  return [...new Set((ranks || []).filter((rank) => Number.isInteger(rank) && valid.has(rank)))].sort(
    (a, b) => a - b,
  );
}

function toggleRank(ranks, rank) {
  if (!Number.isInteger(rank)) return normalizeRanks(ranks);
  const selected = new Set(normalizeRanks(ranks));
  if (selected.has(rank)) {
    selected.delete(rank);
  } else {
    selected.add(rank);
  }
  return normalizeRanks([...selected]);
}

function expandRange(minRank, maxRank) {
  const max = maxRank === null ? ALL_RANKS[ALL_RANKS.length - 1] : maxRank;
  return ALL_RANKS.filter((rank) => rank >= minRank && rank <= max);
}

function describeRanks(ranks) {
  const normalized = normalizeRanks(ranks);
  if (!normalized.length) return "chưa chọn level nào";
  if (isAllRanks(normalized)) return "tất cả level";

  const preset = PRESETS.find((option) => ranksCsv(option.ranks) === ranksCsv(normalized));
  if (preset) return preset.label;

  return normalized.map((rank) => levelLabel(rank)).join(", ");
}

function isAllRanks(ranks) {
  return ranksCsv(ranks) === ranksCsv(ALL_RANKS);
}

function ranksCsv(ranks) {
  return normalizeRanks(ranks).join(",");
}

function levelLabel(rank) {
  return LEVELS.find((level) => level.rank === rank)?.code || `rank ${rank}`;
}

function usernameFromMessage(message) {
  const from = message.from || {};
  return from.username || from.first_name || `telegram_${message.chat?.id || "user"}`;
}

function usernameFromCallback(callback) {
  const from = callback.from || {};
  return from.username || from.first_name || `telegram_${from.id || "user"}`;
}

function onboardingText(username) {
  return [
    `Chào ${username || "bạn"}, đây là bot gửi job Golang đã được scrape và validate tự động.`,
    "",
    "Bạn có thể cấu hình level job muốn nhận để bot lọc notification theo preference cá nhân.",
    "",
    "Commands:",
    "/start - giới thiệu bot và cách dùng",
    "/levels - chọn level job muốn nhận",
  ].join("\n");
}

function nullableNumber(value) {
  if (value === null || value === undefined || value === "") return null;
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : null;
}

function json(value, init = {}) {
  return new Response(JSON.stringify(value), {
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init.headers || {}),
    },
  });
}
