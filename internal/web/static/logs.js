(function () {
  "use strict";

  const table = document.getElementById("logs");
  if (!table) return;
  const body = table.querySelector("tbody");
  let lastID = Number(table.dataset.lastId || "0");

  function utcTime(value) {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return value || "";
    return date.toISOString().replace("T", " ").slice(0, 19);
  }

  function prepend(entry) {
    const row = document.createElement("tr");

    const time = document.createElement("td");
    time.className = "nowrap";
    time.textContent = utcTime(entry.time);
    row.appendChild(time);

    const level = document.createElement("td");
    level.className = "level-" + entry.level;
    level.textContent = entry.level;
    row.appendChild(level);

    const message = document.createElement("td");
    message.textContent = entry.message;
    row.appendChild(message);

    const attrs = document.createElement("td");
    const code = document.createElement("code");
    code.textContent = entry.attrs ? JSON.stringify(entry.attrs) : "{}";
    attrs.appendChild(code);
    row.appendChild(attrs);

    body.prepend(row);
    lastID = Math.max(lastID, Number(entry.id || 0));
  }

  async function poll() {
    try {
      const response = await fetch(
        "/api/logs?after=" + encodeURIComponent(String(lastID)) + "&limit=200",
        { headers: { Accept: "application/json" } },
      );
      if (!response.ok) return;
      const payload = await response.json();
      for (const entry of payload.entries || []) prepend(entry);
      table.dataset.lastId = String(lastID);
    } catch (error) {
      console.error(error);
    }
  }

  window.setInterval(poll, 3000);
  poll();
})();
