import { X } from "lucide-react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { ChooseStep } from "@/components/projects/add/ChooseStep";
import { NewRepositoryDoneStep } from "@/components/projects/add/NewRepositoryDoneStep";
import { ReadyStep } from "@/components/projects/add/ReadyStep";
import { SetupStep } from "@/components/projects/add/SetupStep";
import { useAddRepositoryFlow } from "@/components/projects/add/useAddRepositoryFlow";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/hooks/useI18n";

/**
 * The full-page "Add repository" flow, one screen at a time and no stepper:
 * choose → setting up → ready for an import, choose → created for a
 * repository made from scratch. Leaving mid-flow is fine — anything already
 * imported/scanning keeps running server-side; there is nothing here to save
 * on unmount.
 */
export function AddRepositoryPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const initialProjectId = searchParams.get("project") ?? undefined;

  const { state, startImport, createNewRepository, retryImport, showReady } = useAddRepositoryFlow();

  const handleClose = () => {
    if (location.key === "default") navigate("/projects");
    else navigate(-1);
  };

  return (
    <div className="mx-auto flex w-full max-w-3xl flex-col gap-6">
      <div className="flex items-center gap-3">
        <Button variant="ghost" size="icon" onClick={handleClose} aria-label={t("addRepository.close")}>
          <X className="h-4 w-4" />
        </Button>
        <h1 className="text-title font-semibold">{t("addRepository.title")}</h1>
      </div>

      {state.step === "choose" && (
        <ChooseStep initialProjectId={initialProjectId} onImport={startImport} onCreate={createNewRepository} />
      )}
      {state.step === "setup" && <SetupStep repos={state.repos} onRetry={retryImport} onContinue={showReady} />}
      {state.step === "ready" && (
        <ReadyStep repos={state.repos} projectId={state.projectId ?? ""} projectName={state.projectName} />
      )}
      {state.step === "created" && state.created && (
        <NewRepositoryDoneStep result={state.created} projectId={state.projectId ?? ""} projectName={state.projectName} />
      )}
    </div>
  );
}
