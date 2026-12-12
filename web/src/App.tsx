import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";

import { AuthProvider } from "./auth/AuthProvider";
import { AppShell } from "./components/AppShell";
import { RequireAuth } from "./components/RequireAuth";
import { I18nProvider } from "./i18n/I18nProvider";
import { DeliveriesPage } from "./pages/DeliveriesPage";
import { InboxPage } from "./pages/InboxPage";
import { LoginPage } from "./pages/LoginPage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { RulesPage } from "./pages/RulesPage";
import { SettingsPage } from "./pages/SettingsPage";
import { TokensPage } from "./pages/TokensPage";
import { TopicsPage } from "./pages/TopicsPage";
import { ThemeProvider } from "./theme/ThemeProvider";

export default function App() {
  return (
    <I18nProvider>
      <ThemeProvider>
        <BrowserRouter>
          <AuthProvider>
            <Routes>
              <Route path="/login" element={<LoginPage />} />
              <Route element={<RequireAuth />}>
                <Route element={<AppShell />}>
                  <Route index element={<Navigate to="/inbox" replace />} />
                  <Route path="inbox" element={<InboxPage />} />
                  <Route path="topics" element={<TopicsPage />} />
                  <Route path="rules" element={<RulesPage />} />
                  <Route path="deliveries" element={<DeliveriesPage />} />
                  <Route path="tokens" element={<TokensPage />} />
                  <Route path="settings" element={<SettingsPage />} />
                  <Route path="*" element={<NotFoundPage />} />
                </Route>
              </Route>
            </Routes>
          </AuthProvider>
        </BrowserRouter>
      </ThemeProvider>
    </I18nProvider>
  );
}
