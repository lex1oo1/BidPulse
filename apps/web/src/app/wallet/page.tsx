import { redirect } from "next/navigation";
import { WalletView } from "@/components/WalletView";
import { getServerSession } from "@/lib/server-auth";

export const dynamic = "force-dynamic";

export default async function WalletPage() {
  const session = await getServerSession();
  if (!session) {
    redirect("/login");
  }
  return <WalletView />;
}
