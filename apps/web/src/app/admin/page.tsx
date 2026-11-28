import { redirect } from "next/navigation";
import { AdminPanel } from "@/components/AdminPanel";
import { getServerSession } from "@/lib/server-auth";

export const dynamic = "force-dynamic";

export default async function AdminPage() {
  const session = await getServerSession();
  if (!session) {
    redirect("/login");
  }
  if (session.role !== "admin") {
    return (
      <section className="bp-card">
        <h1>Access Denied</h1>
        <p>Administrator privileges are required to access this page.</p>
      </section>
    );
  }
  return <AdminPanel />;
}
