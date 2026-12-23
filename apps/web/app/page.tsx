import { redirect } from "next/navigation";
import { getSession } from "@/lib/auth";

/**
 * Root route. The first thing visitors see is the sign-in experience — the
 * split layout with the product description on the left and the login panel on
 * the right (apps/web/app/login). Signed-in users skip straight to their
 * workspace. Creating an organization is a secondary action on the login panel.
 */
export default async function Home() {
  const { signedIn } = await getSession();
  redirect(signedIn ? "/admin" : "/login");
}
