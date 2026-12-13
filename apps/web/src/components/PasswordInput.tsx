"use client";

import { useId, useState } from "react";

/** Göster/gizle düğmeli şifre alanı. Düğme etiketin dışında: alanın adı yalnızca etiket metnidir. */
export function PasswordInput({
  label,
  value,
  onChange,
  autoComplete,
  name,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  autoComplete: "current-password" | "new-password";
  name?: string;
}) {
  const [show, setShow] = useState(false);
  const id = useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <span className="password">
        <input
          id={id}
          name={name}
          type={show ? "text" : "password"}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          minLength={autoComplete === "new-password" ? 8 : undefined}
          autoComplete={autoComplete}
          required
        />
        <button type="button" className="link" onClick={() => setShow(!show)} aria-label={`${label} ${show ? "gizle" : "göster"}`}>
          {show ? "Gizle" : "Göster"}
        </button>
      </span>
    </div>
  );
}
