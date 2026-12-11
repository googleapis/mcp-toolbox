// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

document.addEventListener('DOMContentLoaded', async () => {
    const navbarContainer = document.getElementById('navbar-container');
    if (!navbarContainer) {
        return;
    }

    const activeNav = navbarContainer.getAttribute('data-active-nav');
    renderNavbar('navbar-container', activeNav);

    if (activeNav === '/ui/tools') {
        renderMainContent('main-content-container', 'tool-display-area', getToolInstructions());
        const { initTools } = await import('/ui/js/tools.js?v=2');
        initTools();
        const { initializeResize } = await import('/ui/js/resize.js');
        initializeResize();
    } else if (activeNav === '/ui/toolsets') {
        renderMainContent('main-content-container', 'tool-display-area', getToolsetInstructions());
        const { initializeResize } = await import('/ui/js/resize.js');
        initializeResize();
    } else {
        renderMainContent('main-content-container', 'homepage-info', getHomepageInstructions());
    }
});
