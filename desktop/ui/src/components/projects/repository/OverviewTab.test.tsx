import "@testing-library/jest-dom/vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Component, ComponentCheck, ComponentLink, RepositoryModel } from "@/api";
import { OverviewTab } from "@/components/projects/repository/OverviewTab";
import { I18nProvider } from "@/hooks/useI18n";

const { getRepositoryReadiness } = vi.hoisted(() => ({ getRepositoryReadiness: vi.fn() }));

vi.mock("@/api", async () => {
  const actual = await vi.importActual<typeof import("@/api")>("@/api");
  return { ...actual, api: { ...actual.api, getRepositoryReadiness } };
});

function component(id: string, path: string, role: Component["role"]): Component {
  return {
    id,
    repository_id: "repo-1",
    path,
    name: { detected: id },
    role,
    stack: { detected: {} },
    commands: [],
    docs: {},
    gates: {},
    status: "active",
    manually_added: false,
    needs_review: false,
    created_at: "2024-01-01T00:00:00Z",
    updated_at: "2024-01-01T00:00:00Z",
  };
}

const base: RepositoryModel = {
  repository: {
    id: "repo-1",
    name: "acme",
    description: "",
    root_path: "/repo",
    project_ids: [],
    created_at: "2024-01-01T00:00:00Z",
    updated_at: "2024-01-01T00:00:00Z",
  },
  shape: "monorepo",
  components: [
    component("api", "services/api", { detected: "backend", confidence: "exact" }),
    component("web", "apps/web", { detected: "frontend", confidence: "medium" }),
  ],
  checks: [
    { id: "c1", component_id: "api", status: "active", gate: { detected: "required" } },
    { id: "c2", component_id: "api", status: "active", gate: { detected: "advisory" } },
    { id: "c3", component_id: "web", status: "dismissed", gate: { detected: "required" } },
  ] as unknown as ComponentCheck[],
  links: [{ id: "l1", status: "confirmed" }, { id: "l2", status: "suggested" }] as unknown as ComponentLink[],
  incoming_links: [],
  resources: [],
  linked_components: [],
  environments: [],
  review: [],
};

const withReview: RepositoryModel = {
  ...base,
  review: [{ kind: "role", entity_id: "web", repository_id: "repo-1", component_id: "web", confidence: "medium" }],
};

function renderTab(model: RepositoryModel, onOpenComponent = vi.fn()) {
  render(
    <I18nProvider>
      <MemoryRouter>
        <OverviewTab model={model} onReload={() => {}} onOpenComponent={onOpenComponent} onOpenTab={() => {}} />
      </MemoryRouter>
    </I18nProvider>,
  );
  return onOpenComponent;
}

describe("OverviewTab", () => {
  beforeEach(() => {
    getRepositoryReadiness.mockReset().mockResolvedValue({
      repository_id: "repo-1",
      steps: [{ id: "scan", status: "done", action: "run", depends_on: [] }],
      done: 1,
      skipped: 0,
      total: 1,
      complete: true,
      dismissed: false,
      run_all: { tasks: 0, runs: 0, steps: [] },
    });
    window.localStorage.clear();
  });

  it("leads with the setup line, then one summary sentence and the components, without stat tiles", async () => {
    const onOpenComponent = renderTab(base);

    expect(await screen.findByText("Setup complete")).toBeInTheDocument();
    expect(screen.getByText("2 checks (1 required) · 1 connections")).toBeInTheDocument();
    expect(screen.queryByText("Required checks")).not.toBeInTheDocument();
    expect(screen.queryByText(/guesses to check/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /api/ }));
    expect(onOpenComponent).toHaveBeenCalledWith("api");
  });

  it("keeps the scan's guesses folded behind one optional line until the person opens it", async () => {
    renderTab(withReview);

    const trigger = screen.getByRole("button", { name: /^1 guesses to check \(optional\)/ });
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(trigger).toHaveTextContent("The detected values are already in use. Change only what is wrong.");
    expect(screen.queryByText(/Is .* a Frontend component\?/)).not.toBeInTheDocument();

    fireEvent.click(trigger);

    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText(/Is .* a Frontend component\?/)).toBeInTheDocument();

    fireEvent.click(trigger);
    expect(screen.queryByText(/Is .* a Frontend component\?/)).not.toBeInTheDocument();
  });
});
