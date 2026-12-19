export interface Page {
  title: string;
  headline: string;
  story: string;
  image: string;
  model?: string;
  video?: string;
  onshape?: string;
}

export interface Tour {
  team: string;
  season: string;
  pages: Page[];
}

export const media = (name: string) => '/api/presenter/media/' + encodeURIComponent(name);

export async function request(path = '', options: RequestInit = {}) {
  const response = await fetch('/api/presenter' + path, {
    ...options,
    headers: { 'X-Bromeliad-Editor': '1', ...options.headers },
  });
  if (!response.ok) {
    const details = await response.json().catch(() => null);
    throw new Error(details?.error ?? 'Tour unavailable. Start the local Bromeliad presenter service.');
  }
  return response;
}
