import { AuctionRoom } from "@/components/AuctionRoom";

export default async function AuctionRoomPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  return <AuctionRoom auctionId={id} />;
}
