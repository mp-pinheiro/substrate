# Filesystem staging

Substrate does not stage filesystem writes for promotion. The shell guard can block governed commands before they run, and the post-tool scan can report governed changes after they happen. A scan cannot undo a write or its other effects.

Use a separate checkout for work you need to inspect before sharing. The [workspace procedure](../guides/daily-workflow.md#use-a-separate-checkout) explains how to create and remove one. Keep sensitive paths and production credentials out of a test checkout.

The Linux OverlayFS experiment showed that a private mount can hold writes until its upper layer is discarded. It did not provide an approval or apply command. Such a mount only stages writes through its own view. Network requests, writable mounts, sockets and repository metadata outside the mount need separate controls.
