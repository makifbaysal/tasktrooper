import { dialog, type BrowserWindow, type MessageBoxOptions } from "electron";

/**
 * The person's own yes, in a native dialog, before agents may use this
 * computer's simulators and emulators. The account's page can ask; only this
 * dialog, drawn by this app, can agree.
 */

export const ALLOW_BUTTON = 0;
export const CANCEL_BUTTON = 1;

export function devicesConsentDialog(): MessageBoxOptions {
  return {
    type: "question",
    title: "TaskTrooper",
    message: "Let agents use simulators and emulators on this computer?",
    detail: [
      "Agents working on tasks assigned to you can then take a running simulator or emulator nobody uses, install the task's app, and tap, type and take screenshots in it. The screenshots can be attached to the task.",
      "",
      "A device with an app one company's agents opened is not given to another company's agents while that app is on it. A phone you plug in is never used.",
      "",
      "You can turn this off again in Settings at any time.",
    ].join("\n"),
    buttons: ["Allow", "Cancel"],
    // Return and Escape both decline.
    defaultId: CANCEL_BUTTON,
    cancelId: CANCEL_BUTTON,
    noLink: true,
  };
}

export async function confirmAgentDevices(window: BrowserWindow | null): Promise<boolean> {
  const options = devicesConsentDialog();
  const result =
    window && !window.isDestroyed() ? await dialog.showMessageBox(window, options) : await dialog.showMessageBox(options);
  return result.response === ALLOW_BUTTON;
}
