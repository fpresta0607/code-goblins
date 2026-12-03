import assert from "node:assert/strict";
import { test } from "node:test";
import { codexChoice, effortsInOrder, effortTone, engineCommand, modelLabel, modelsInOrder, settingCommand } from "./engine-choices.ts";
import type { HarnessPanel } from "./terminalStream.ts";

const panel = (...texts: string[]): HarnessPanel => ({ rows: [], hints: [], choices: texts.map((text, at) => ({ text, number: at + 1, isFocused: at === 0 })) });

test("engineCommand sets Claude Code's and pi's model and effort at once, and leaves Codex to its picker", () => {
  // Arrange
  const cases: [string, "model" | "effort", string, string | null][] = [
    ["claude", "model", "claude-sonnet-5-5", "/model claude-sonnet-5-5"],
    ["claude", "effort", "xhigh", "/effort xhigh"],
    ["pi", "model", "openrouter/z-ai/glm-5.3-flash", "/model openrouter/z-ai/glm-5.3-flash"],
    ["pi", "effort", "high", "/thinking high"],
    ["codex", "model", "gpt-6-astra", null],
    ["codex", "effort", "high", null],
  ];

  for (const [harness, setting, value, want] of cases) {
    // Act
    const got = engineCommand(harness, setting, value);

    // Assert
    assert.equal(got, want, harness + " " + setting);
  }
});

test("settingCommand reads the settings the box has a control for, and nothing else", () => {
  // Arrange
  const cases: [string, string, ReturnType<typeof settingCommand>][] = [
    ["claude", "/effort", { setting: "effort", value: "" }],
    ["claude", "/effort  high ", { setting: "effort", value: "high" }],
    ["claude", "/model sonnet", { setting: "model", value: "sonnet" }],
    ["codex", "/model", { setting: "model", value: "" }],
    ["pi", "/thinking low", { setting: "effort", value: "low" }],
    ["claude", "/thinking", null],
    ["pi", "/effort", null],
    ["claude", "/models", null],
    ["claude", "please /model", null],
    ["claude", "", null],
  ];

  for (const [harness, text, want] of cases) {
    // Act
    const got = settingCommand(harness, text);

    // Assert
    assert.deepEqual(got, want, harness + " " + JSON.stringify(text));
  }
});

test("codexChoice finds the model by slug or name and the effort by its word, never a longer name", () => {
  // Arrange
  const models = panel("gpt-6-sol-mini  Small and fast", "gpt-6-sol (current)  Frontier", "GPT-6.1 Terra  Balanced");
  const efforts = panel("Low", "Medium (default)", "High", "Extra high");

  // Act and Assert
  assert.equal(codexChoice(models, "model", "gpt-6-sol"), 1);
  assert.equal(codexChoice(models, "model", "gpt-6.1-terra", "GPT-6.1 Terra"), 2);
  assert.equal(codexChoice(models, "model", "gpt-7"), -1);
  assert.equal(codexChoice(efforts, "effort", "medium"), 1);
  assert.equal(codexChoice(efforts, "effort", "xhigh"), 3);
  assert.equal(codexChoice(efforts, "effort", "minimal"), -1);
  assert.equal(codexChoice(models, "effort", "high"), -1);
});

test("effort levels sort from the least to the most and take their tones", () => {
  // Arrange
  const levels = ["max", "low", "xhigh", "medium", "high", "minimal", "off"];

  // Act
  const ordered = effortsInOrder(levels);

  // Assert
  assert.deepEqual(ordered, ["off", "minimal", "low", "medium", "high", "xhigh", "max"]);
  assert.deepEqual(ordered.map(effortTone), ["dull", "dull", "light", "green", "teal", "purple", "max"]);
  assert.equal(effortTone("auto"), "plain");
});

// A Claude Code catalog as the board reads it, with the family name alone
// that Claude Code's own model options add (#3179), and the id the catalog
// holds each under: claude-opus-5-5 for Opus 5.5, and fable for Fable.
const CLAUDE = ["Fable", "Fable 5", "Fable 5.1", "Fable 5.2", "Haiku 4.5", "Haiku 5.5", "Opus 4.6", "Opus 4.7", "Opus 4.8", "Opus 5", "Opus 5.5", "Sonnet 4.6", "Sonnet 5", "Sonnet 5.5"];
const OLDER = ["Fable 5.1", "Fable 5", "Haiku 4.5", "Opus 5", "Opus 4.8", "Opus 4.7", "Opus 4.6", "Sonnet 5", "Sonnet 4.6"];
const claudeId = (name: string) => /\d/.test(name) ? "claude-" + name.toLowerCase().replace(/[ .]/g, "-") : name.toLowerCase();
const claude = (names: string[]) => names.map((name) => ({ id: claudeId(name), name }));

test("the model pane lists the model the session runs, then the newest of each family, then older versions, and no two entries for one model", () => {
  // Arrange
  const cases: [string, { id: string; name: string }[], string, string[]][] = [
    ["running the newest Opus", claude(CLAUDE), "claude-opus-5-5", ["Opus 5.5", "Fable 5.2", "Haiku 5.5", "Sonnet 5.5", ...OLDER].map(claudeId)],
    ["running an older Opus", claude(CLAUDE), "claude-opus-4-8", ["Opus 4.8", "Fable 5.2", "Haiku 5.5", "Opus 5.5", "Sonnet 5.5", ...OLDER.filter((name) => name !== "Opus 4.8")].map(claudeId)],
    ["running nothing listed", claude(CLAUDE), "", ["Fable 5.2", "Haiku 5.5", "Opus 5.5", "Sonnet 5.5", ...OLDER].map(claudeId)],
    ["running a family name alone", claude(CLAUDE), "fable", ["Fable", "Fable 5.2", "Haiku 5.5", "Opus 5.5", "Sonnet 5.5", ...OLDER].map(claudeId)],
    ["one model under a dated and an undated id, and a 1M window",
      [{ id: "claude-haiku-4-5", name: "Haiku 4.5" }, { id: "claude-haiku-4-5-20251001", name: "claude-haiku-4-5-20251001" }, { id: "claude-opus-5-5", name: "claude-opus-5-5" }, { id: "claude-opus-5-5[1m]", name: "claude-opus-5-5[1m]" }],
      "", ["claude-haiku-4-5", "claude-opus-5-5", "claude-opus-5-5[1m]"]],
    ["Codex's tiers and a default",
      [{ id: "default", name: "Default" }, { id: "gpt-6-astra", name: "GPT-6-Astra" }, { id: "gpt-6-sol", name: "GPT-6-Sol" }, { id: "gpt-6.1-sol", name: "GPT-6.1-Sol" }],
      "gpt-6-astra", ["gpt-6-astra", "default", "gpt-6.1-sol", "gpt-6-sol"]],
    ["one model from two of pi's providers, under one name",
      [{ id: "openrouter/z-ai/glm-5.3-flash", name: "GLM 5.3 Flash" }, { id: "zai/glm-5.3-flash", name: "GLM 5.3 Flash" }, { id: "zai/glm-5.2-flash", name: "GLM 5.2 Flash" }],
      "zai/glm-5.3-flash", ["zai/glm-5.3-flash", "openrouter/z-ai/glm-5.3-flash", "zai/glm-5.2-flash"]],
  ];

  for (const [label, models, runs, expected] of cases) {
    // Act
    const ordered = modelsInOrder(models, models.find((model) => model.id === runs));

    // Assert
    assert.deepEqual(ordered.map((model) => model.id), expected, label);
  }
});

test("a model's label names the window its name adds, so it reads apart from the model without it", () => {
  // Arrange
  const cases: [string, string][] = [
    ["claude-opus-5-5", "Opus 5.5"],
    ["claude-opus-5-5[1m]", "Opus 5.5 1M"],
    ["Opus 5.5", "Opus 5.5"],
    ["openrouter/z-ai/glm-5.3-flash", "GLM 5.3 Flash"],
  ];

  for (const [name, expected] of cases) {
    // Act
    const label = modelLabel(name);

    // Assert
    assert.equal(label, expected, name);
  }
});
