import React from "react";
import ReactDOM from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import App from "./App";
import { ErrorBoundary } from "./components/feedback/ErrorBoundary";
import { ToastProvider } from "./components/feedback/Toast";
import { isAbortError } from "./lib/api";
import { watchTypedText } from "./lib/unsavedText";
import { initTheme } from "./lib/theme";
import "./index.css";

// Apply the stored light/dark/system preference before the first paint.
initTheme();
watchTypedText();

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // A cancelled request (route change, unmounted board or drawer) is not
      // a failure: never retry it or surface it as an error.
      retry: (failureCount, error) => !isAbortError(error) && failureCount < 1,
      refetchOnWindowFocus: false,
      staleTime: 15_000,
    },
  },
});

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <BrowserRouter>
          <ErrorBoundary>
            <App />
          </ErrorBoundary>
        </BrowserRouter>
      </ToastProvider>
    </QueryClientProvider>
  </React.StrictMode>,
);
