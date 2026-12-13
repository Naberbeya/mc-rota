export function roleLabel(role: string) {
  return role === "owner" ? "Sahip" : role === "admin" ? "Yönetici" : "Üye";
}
