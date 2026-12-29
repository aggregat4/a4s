import { bootstrapListsApp } from "./main.js";
import { serviceWorkerURL } from "../shared/trusted-types.js";
import { SEED_LIST_CONFIGS } from "./demo-seeds.js";

// The page's only script. It is a file because the server's
// Content-Security-Policy allows no scripts in the page itself.
void bootstrapListsApp({ seedConfigs: SEED_LIST_CONFIGS });

if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register(serviceWorkerURL()).catch((err) => {
    console.error("Service Worker registration failed:", err);
  });
}
