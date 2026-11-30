---
key: guard.remote_ui_evidence_unavailable
version: 2
---
This run happened on the assignee's own computer, not in this pod, and a remote run's browser and mobile device tools are withheld there (they would act on this pod's own filesystem and devices, not the computer actually running the session) — so the screenshot/DOM evidence this gate asks for could not be collected. The task moves to human_uat instead of being rejected again: open the changed screens yourself and record what you observe before approving.
