"use client";

import React, { useState } from "react";
import { useRouter } from "next/navigation";
import { useAuth } from "@/context/AuthContext";

export default function LoginPage() {
  const router = useRouter();
  const { login, register } = useAuth();
  const [mode, setMode] = useState<"login" | "register">("login");
  const [email, setEmail] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setSubmitting(true);
    try {
      if (mode === "login") {
        await login(email, password);
      } else {
        await register(email, displayName, password);
      }
      router.push("/");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Authentication failed");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <section className="bp-card bp-stack">
      <div className="bp-row">
        <button
          type="button"
          className={mode === "login" ? "bp-btn" : "bp-btn bp-btn-secondary"}
          onClick={() => setMode("login")}
        >
          Sign In
        </button>
        <button
          type="button"
          className={mode === "register" ? "bp-btn" : "bp-btn bp-btn-secondary"}
          onClick={() => setMode("register")}
        >
          Create Account
        </button>
      </div>

      <h1>{mode === "login" ? "Sign in to BidPulse" : "Create Bidder Account"}</h1>

      {error ? <div className="bp-alert bp-alert-error">{error}</div> : null}

      <form onSubmit={handleSubmit} className="bp-stack">
        <div>
          <label className="bp-label" htmlFor="auth-email">
            Email
          </label>
          <input
            id="auth-email"
            type="email"
            required
            className="bp-input"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </div>

        {mode === "register" ? (
          <div>
            <label className="bp-label" htmlFor="auth-name">
              Display Name
            </label>
            <input
              id="auth-name"
              type="text"
              required
              minLength={2}
              maxLength={80}
              className="bp-input"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </div>
        ) : null}

        <div>
          <label className="bp-label" htmlFor="auth-pw">
            Password (minimum 12 characters)
          </label>
          <input
            id="auth-pw"
            type="password"
            required
            minLength={12}
            className="bp-input"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </div>

        <button type="submit" className="bp-btn" disabled={submitting}>
          {submitting ? "Working..." : mode === "login" ? "Sign In" : "Register"}
        </button>
      </form>
    </section>
  );
}
