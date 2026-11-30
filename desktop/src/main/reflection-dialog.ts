import { dialog, type BrowserWindow, type MessageBoxOptions } from "electron";
import { ALLOW_BUTTON, CANCEL_BUTTON } from "./keys/consent.js";

/**
 * The person's own yes before their company's reflection runs on this
 * computer, on their account. The account's remote page can ask for it; only
 * this dialog, drawn by this app, can agree.
 */
export function reflectionConsentDialog(): MessageBoxOptions {
  return {
    type: "question",
    title: "TaskTrooper",
    message: "Let your company run reflection on this computer?",
    detail: [
      "From time to time this computer will read a summary of your whole team's agent runs, reviews and comments with your own Claude Code account, and send back proposed changes to the company's agents.",
      "",
      "Your account pays for it. The session gets no tools, no files and none of your settings. You can withdraw at any time.",
    ].join("\n"),
    buttons: ["Allow", "Cancel"],
    defaultId: CANCEL_BUTTON,
    cancelId: CANCEL_BUTTON,
    noLink: true,
  };
}

export async function confirmReflection(window: BrowserWindow | null): Promise<boolean> {
  const options = reflectionConsentDialog();
  const result =
    window && !window.isDestroyed() ? await dialog.showMessageBox(window, options) : await dialog.showMessageBox(options);
  return result.response === ALLOW_BUTTON;
}
