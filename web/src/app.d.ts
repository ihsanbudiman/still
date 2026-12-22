declare global {
  namespace App {
    interface PageState {
      issuePanelKey?: string;
      issuePanelBack?: boolean;
      timeline?: { project: string; collapsed: string[] };
    }
  }
}

export {};
