import { useEffect, useState } from "react";
import { Navigate, Route, Routes, useLocation } from "react-router-dom";
import { getToken } from "./api/client";
import LoginPage from "./pages/LoginPage";
import BucketsPage from "./pages/BucketsPage";
import FilesPage from "./pages/FilesPage";
import CredentialsPage from "./pages/CredentialsPage";
import ProvidersPage from "./pages/ProvidersPage";
import AppKeysPage from "./pages/AppKeysPage";
import Shell from "./components/Shell";

export default function App() {
  const [token, setToken] = useState(getToken());
  const location = useLocation();
  useEffect(() => {
    setToken(getToken());
  }, [location.pathname]);
  if (!token) {
    return <LoginPage />;
  }
  return (
    <Shell>
      <Routes>
        <Route path="/" element={<BucketsPage />} />
        <Route path="/buckets/:provider/:bucket" element={<FilesPage />} />
        <Route path="/credentials" element={<CredentialsPage />} />
        <Route path="/providers" element={<ProvidersPage />} />
        <Route path="/keys" element={<AppKeysPage />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </Shell>
  );
}
