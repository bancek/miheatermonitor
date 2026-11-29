(function () {
  "use strict";

  const charts = new Map();
  const rangeMs = {
    "6h": 6 * 60 * 60 * 1000,
    "24h": 24 * 60 * 60 * 1000,
    "7d": 7 * 24 * 60 * 60 * 1000,
    "30d": 30 * 24 * 60 * 60 * 1000,
  };
  const colors = {
    available: "#16a34a",
    on: "#f59e0b",
    target: "#2563eb",
    current: "#dc2626",
  };

  function selectedRange() {
    const select = document.getElementById("range");
    return select ? select.value : "24h";
  }

  function binary(value) {
    if (value === null || value === undefined) return null;
    return value ? 1 : 0;
  }

  function labelsFor(points) {
    return points.map((point) => {
      const date = new Date(point.ts);
      return date.toLocaleString([], {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      });
    });
  }

  function chartConfig(labels, points) {
    return {
      type: "line",
      data: {
        labels,
        datasets: [
          {
            label: "Available",
            data: points.map((point) => binary(point.available)),
            yAxisID: "binary",
            borderColor: colors.available,
            backgroundColor: colors.available,
            stepped: true,
            pointRadius: 0,
            borderWidth: 1,
          },
          {
            label: "On",
            data: points.map((point) => binary(point.is_on)),
            yAxisID: "binary",
            borderColor: colors.on,
            backgroundColor: colors.on,
            stepped: true,
            pointRadius: 0,
            borderWidth: 1,
          },
          {
            label: "Target °C",
            data: points.map((point) => point.target_temperature),
            yAxisID: "temperature",
            borderColor: colors.target,
            backgroundColor: colors.target,
            pointRadius: 0,
            borderWidth: 2,
            tension: 0.15,
          },
          {
            label: "Current °C",
            data: points.map((point) => point.current_temperature),
            yAxisID: "temperature",
            borderColor: colors.current,
            backgroundColor: colors.current,
            pointRadius: 0,
            borderWidth: 2,
            tension: 0.15,
          },
        ],
      },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        animation: false,
        interaction: { mode: "index", intersect: false },
        plugins: {
          legend: { position: "bottom" },
        },
        scales: {
          x: {
            ticks: { maxTicksLimit: 8, autoSkip: true },
            grid: { display: false },
          },
          temperature: {
            position: "left",
            title: { display: true, text: "°C" },
            suggestedMin: 17,
            suggestedMax: 24,
          },
          binary: {
            position: "right",
            min: 0,
            max: 1,
            ticks: {
              stepSize: 1,
              callback: (value) => (value === 1 ? "yes" : "no"),
            },
            grid: { drawOnChartArea: false },
          },
        },
      },
    };
  }

  async function loadChart(canvas) {
    const did = canvas.dataset.did;
    if (!did) return;
    const now = new Date();
    const from = new Date(now.getTime() - rangeMs[selectedRange()]);
    const url =
      "/api/heaters/" +
      encodeURIComponent(did) +
      "/history?from=" +
      encodeURIComponent(from.toISOString()) +
      "&to=" +
      encodeURIComponent(now.toISOString());
    const response = await fetch(url, {
      headers: { Accept: "application/json" },
    });
    if (!response.ok)
      throw new Error("history request failed: " + response.status);
    const payload = await response.json();
    const points = payload.points || [];
    const labels = labelsFor(points);
    const config = chartConfig(labels, points);
    const existing = charts.get(did);
    if (existing) {
      existing.data.labels = labels;
      existing.data.datasets.forEach((dataset, index) => {
        dataset.data = config.data.datasets[index].data;
      });
      existing.update("none");
      return;
    }
    charts.set(did, new Chart(canvas, config));
  }

  function loadAll() {
    document.querySelectorAll("canvas.heater-chart").forEach((canvas) => {
      loadChart(canvas).catch((error) => console.error(error));
    });
  }

  function updateText(card, selector, value) {
    const node = card.querySelector(selector);
    if (node) node.textContent = value;
  }

  function formatTemperature(value) {
    return value === null || value === undefined
      ? "-"
      : value.toFixed(2) + " °C";
  }

  async function refreshStatus() {
    try {
      const response = await fetch("/api/heaters", {
        headers: { Accept: "application/json" },
      });
      if (!response.ok) return;
      const payload = await response.json();
      for (const heater of payload.heaters || []) {
        const card = document.querySelector(
          '.heater-card[data-did="' + CSS.escape(heater.did) + '"]',
        );
        if (!card) continue;
        updateText(card, ".js-available", heater.available ? "yes" : "no");
        updateText(card, ".js-on", heater.is_on ? "on" : "off");
        updateText(
          card,
          ".js-target",
          formatTemperature(heater.target_temperature),
        );
        updateText(
          card,
          ".js-current",
          formatTemperature(heater.current_temperature),
        );
        updateText(card, ".js-updated", heater.last_updated || "-");
      }
    } catch (error) {
      console.error(error);
    }
  }

  document.addEventListener("DOMContentLoaded", () => {
    const range = document.getElementById("range");
    if (range) range.addEventListener("change", loadAll);
    loadAll();
    refreshStatus();
    window.setInterval(refreshStatus, 30000);
  });
})();
