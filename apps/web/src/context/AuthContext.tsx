"use client";

import React, { createContext, useCallback, useContext, useEffect, useState } from "react";
import { apiClient, setInMemoryCsrfToken } from "@/lib/api-client";
import type { AuthUser, SessionUser, Wallet } from "@/lib/contracts";
import { sharedSocket } from "@/lib/phoenix-socket";

interface AuthContextValue {
  user: SessionUser | null;
  wallet: Wallet | null;
  loading: boolean;
  refreshWallet: () => Promise<void>;
  login: (email: string, password: string) => Promise<void>;
  register: (email: string, displayName: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

function toSessionUser(authed: AuthUser): SessionUser {
  return {
    user_id: authed.user_id,
    display_name: authed.display_name,
    role: authed.role,
  };
}

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [user, setUser] = useState<SessionUser | null>(null);
  const [wallet, setWallet] = useState<Wallet | null>(null);
  const [loading, setLoading] = useState(true);

  const refreshWallet = useCallback(async () => {
    try {
      const w = await apiClient.getWallet();
      setWallet(w);
    } catch {
      setWallet(null);
    }
  }, []);

  const hydrateSession = useCallback(async () => {
    try {
      const me = await apiClient.me();
      setInMemoryCsrfToken(me.csrf_token);
      setUser(toSessionUser(me));
      await refreshWallet();
    } catch {
      setInMemoryCsrfToken("");
      setUser(null);
      setWallet(null);
    } finally {
      setLoading(false);
    }
  }, [refreshWallet]);

  useEffect(() => {
    void hydrateSession();
  }, [hydrateSession]);

  const login = useCallback(
    async (email: string, password: string) => {
      const authed = await apiClient.login({ email, password });
      setInMemoryCsrfToken(authed.csrf_token);
      setUser(toSessionUser(authed));
      await refreshWallet();
    },
    [refreshWallet]
  );

  const register = useCallback(
    async (email: string, displayName: string, password: string) => {
      const authed = await apiClient.register({
        email,
        display_name: displayName,
        password,
      });
      setInMemoryCsrfToken(authed.csrf_token);
      setUser(toSessionUser(authed));
      await refreshWallet();
    },
    [refreshWallet]
  );

  const logout = useCallback(async () => {
    try {
      await apiClient.logout();
    } finally {
      setInMemoryCsrfToken("");
      setUser(null);
      setWallet(null);
      sharedSocket.disconnect();
      window.location.href = "/login";
    }
  }, []);

  return (
    <AuthContext.Provider
      value={{ user, wallet, loading, refreshWallet, login, register, logout }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) {
    throw new Error("useAuth must be used inside AuthProvider");
  }
  return ctx;
}
