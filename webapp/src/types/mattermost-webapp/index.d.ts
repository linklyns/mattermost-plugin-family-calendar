export interface PluginRegistry {
    registerPostTypeComponent(typeName: string, component: React.ElementType): void
    registerReducer(reducer: import('redux').Reducer): void
    registerProduct(
        baseURL: string,
        switcherIcon: string,
        switcherText: string,
        switcherLinkURL: string,
        mainComponent: React.ComponentType,
        headerCentreComponent: React.ComponentType,
        headerRightComponent: React.ComponentType,
        showTeamSidebar: boolean,
    ): void
    registerWebSocketEventHandler(event: string, handler: (message: {data: Record<string, string>}) => void): void

    // Add more if needed from https://developers.mattermost.com/extend/plugins/webapp/reference
}
