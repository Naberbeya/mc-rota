import { redirect } from "next/navigation";

export default async function OldGroup({ params }: { params: Promise<{ id: string }> }) {
  redirect(`/sunucu/${(await params).id}`);
}
