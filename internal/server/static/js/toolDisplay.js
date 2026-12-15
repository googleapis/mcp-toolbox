// Copyright 2025 Google LLC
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

import { handleRunTool, displayResults, updateLastResults } from './runTool.js';
import { createGoogleAuthMethodItem } from './auth.js'
import { escapeHtml } from './sanitize.js'
import { createMcpHeaders, createMcpRequestBody, MCP_PROTOCOL_VERSION } from './mcpClient.js';

let activeTool = null;
let activeUpdateLastResults = null;
const toolHeadersMap = new Map();
const registeredToolsMap = new Map();
let activeHeaders = {
    "Content-Type": "application/json"
};

/**
 * Registers the current toolset manifests so the MCP Apps host bridge can
 * enforce tool-level UI visibility (`_meta.ui.visibility`).
 * @param {!Array<Object>} tools The tools returned by `tools/list`.
 */
export function setRegisteredTools(tools) {
    registeredToolsMap.clear();
    if (!Array.isArray(tools)) return;
    tools.forEach(tool => {
        if (tool && typeof tool.name === 'string') {
            registeredToolsMap.set(tool.name, tool);
        }
    });
}

/**
 * Checks whether an embedded MCP App iframe is permitted to invoke `toolName`.
 * Per the MCP Apps specification (SEP-1865), an app may invoke its own associated
 * tool or any registered tool in the active toolset whose `_meta.ui.visibility`
 * includes `"app"` (defaulting to `["model", "app"]` when omitted).
 */
function isAppCallableTool(toolName, associatedToolId) {
    if (toolName === associatedToolId) {
        return true;
    }
    const targetTool = registeredToolsMap.get(toolName);
    if (!targetTool) {
        return false;
    }
    const visibility = targetTool._meta?.ui?.visibility || targetTool.ui?.visibility;
    if (!Array.isArray(visibility) || visibility.length === 0) {
        return true;
    }
    return visibility.includes('app');
}

// Bounds applied to the height an MCP App may request via
// `ui/notifications/size-changed`. The app is untrusted input, so the requested
// value is clamped to keep the playground layout usable.
const MIN_APP_IFRAME_HEIGHT = 480;
const MAX_APP_IFRAME_HEIGHT = 10000;

// Display modes the playground host is able to render. Anything else requested
// by an app falls back to 'inline'.
const SUPPORTED_DISPLAY_MODES = new Set(['inline', 'fullscreen']);

/**
 * Helper function to create form inputs for parameters.
 */
function createParamInput(param, toolId) {
    const paramItem = document.createElement('div');
    paramItem.className = 'param-item';

    const label = document.createElement('label');
    const INPUT_ID = `param-${toolId}-${param.name}`;
    const NAME_TEXT = document.createTextNode(param.name);
    label.setAttribute('for', INPUT_ID);
    label.appendChild(NAME_TEXT);

    const IS_AUTH_PARAM = param.authServices && param.authServices.length > 0;
    let additionalLabelText = '';
    if (IS_AUTH_PARAM) {
        additionalLabelText += ' (auth)';
    }
    if (!param.required) {
        additionalLabelText += ' (optional)';
    }

    if (additionalLabelText) {
        const additionalSpan = document.createElement('span');
        additionalSpan.textContent = additionalLabelText;
        additionalSpan.classList.add('param-label-extras');
        label.appendChild(additionalSpan);
    }
    paramItem.appendChild(label);

    const inputCheckboxWrapper = document.createElement('div');
    const inputContainer = document.createElement('div');
    inputCheckboxWrapper.className = 'input-checkbox-wrapper';
    inputContainer.className = 'param-input-element-container';

    // Build parameter's value input box.
    const PLACEHOLDER_LABEL = param.label;
    let inputElement;
    let boolValueLabel = null;

    if (param.type === 'textarea') {
        inputElement = document.createElement('textarea');
        inputElement.rows = 3;
        inputContainer.appendChild(inputElement);
    } else if(param.type === 'checkbox') {
        inputElement = document.createElement('input');
        inputElement.type = 'checkbox';
        inputElement.title = PLACEHOLDER_LABEL;
        inputElement.checked = false;

        // handle true/false label for boolean params
        boolValueLabel = document.createElement('span');
        boolValueLabel.className = 'checkbox-bool-label';
        boolValueLabel.textContent = inputElement.checked ? ' true' : ' false';

        inputContainer.appendChild(inputElement); 
        inputContainer.appendChild(boolValueLabel); 

        inputElement.addEventListener('change', () => {
            boolValueLabel.textContent = inputElement.checked ? ' true' : ' false';
        });
    } else {
        inputElement = document.createElement('input');
        inputElement.type = param.type;
        inputContainer.appendChild(inputElement);
    }

    inputElement.id = INPUT_ID;
    inputElement.name = param.name;
    inputElement.classList.add('param-input-element');

    if (IS_AUTH_PARAM) {
        inputElement.disabled = true;
        inputElement.classList.add('auth-param-input');
        if (param.type !== 'checkbox') {
            inputElement.placeholder = param.authServices;
        }
    } else if (param.type !== 'checkbox') {
        inputElement.placeholder = PLACEHOLDER_LABEL ? PLACEHOLDER_LABEL.trim() : '';
    }
    inputCheckboxWrapper.appendChild(inputContainer);

    // create the "Include Param" checkbox
    const INCLUDE_CHECKBOX_ID = `include-${INPUT_ID}`;
    const includeContainer = document.createElement('div');
    const includeCheckbox = document.createElement('input');

    includeContainer.className = 'include-param-container';
    includeCheckbox.type = 'checkbox';
    includeCheckbox.id = INCLUDE_CHECKBOX_ID;
    includeCheckbox.name = `include-${param.name}`;
    includeCheckbox.title = 'Include this parameter'; // Add a tooltip

    // default to checked, unless it's an optional parameter
    includeCheckbox.checked = param.required;

    includeContainer.appendChild(includeCheckbox);
    inputCheckboxWrapper.appendChild(includeContainer);

    paramItem.appendChild(inputCheckboxWrapper);

    // function to update UI based on checkbox state
    const updateParamIncludedState = () => {
        const isIncluded = includeCheckbox.checked;
        if (isIncluded) {
            paramItem.classList.remove('disabled-param');
            if (!IS_AUTH_PARAM) {
                 inputElement.disabled = false;
            }
            if (boolValueLabel) {
                boolValueLabel.classList.remove('disabled');
            }
        } else {
            paramItem.classList.add('disabled-param');
            inputElement.disabled = true;
            if (boolValueLabel) {
                boolValueLabel.classList.add('disabled');
            }
        }
    };

    // add event listener to the include checkbox
    includeCheckbox.addEventListener('change', updateParamIncludedState);
    updateParamIncludedState(); 

    return paramItem;
}

/**
 * Function to create the header editor popup modal.
 * @param {string} toolId The unique identifier for the tool.
 * @param {!Object<string, string>} currentHeaders The current headers.
 * @param {function(!Object<string, string>): void} saveCallback A function to be
 *     called when the "Save" button is clicked and the headers are successfully
 *     parsed. The function receives the updated headers object as its argument.
 * @return {!HTMLDivElement} The outermost div element of the created modal.
 */
function createHeaderEditorModal(toolId, currentHeaders, toolParameters, authRequired, saveCallback) {
    const MODAL_ID = `header-modal-${toolId}`;
    let modal = document.getElementById(MODAL_ID);

    if (modal) {
        modal.remove(); 
    }

    modal = document.createElement('div');
    modal.id = MODAL_ID;
    modal.className = 'header-modal';

    const modalContent = document.createElement('div');
    const modalHeader = document.createElement('h5');
    const headersTextarea = document.createElement('textarea');

    modalContent.className = 'header-modal-content';
    modalHeader.textContent = 'Edit Request Headers';
    headersTextarea.id = `headers-textarea-${toolId}`;
    headersTextarea.className = 'headers-textarea';
    headersTextarea.rows = 10;
    headersTextarea.value = JSON.stringify(currentHeaders, null, 2);

    // handle authenticated params
    const authProfileNames = new Set();
    toolParameters.forEach(param => {
        const isAuthParam = param.authServices && param.authServices.length > 0;
        if (isAuthParam && param.authServices) {
             param.authServices.forEach(name => authProfileNames.add(name));
        }
    });

    // handle authorized invocations
    if (authRequired && authRequired.length > 0) {
        authRequired.forEach(name => authProfileNames.add(name));
    }

    modalContent.appendChild(modalHeader);
    modalContent.appendChild(headersTextarea);

    if (authProfileNames.size > 0 || authRequired.length > 0) {
        const authHelperSection = document.createElement('div');
        authHelperSection.className = 'auth-helper-section';
        const authList = document.createElement('div');
        authList.className = 'auth-method-list';

        authProfileNames.forEach(profileName => {
            const authItem = createGoogleAuthMethodItem(toolId, profileName);
            authList.appendChild(authItem);
        });
        authHelperSection.appendChild(authList);
        modalContent.appendChild(authHelperSection);
    }

    const modalActions = document.createElement('div');
    const closeButton = document.createElement('button');
    const saveButton = document.createElement('button');
    const authTokenDropdown = createAuthTokenInfoDropdown();

    modalActions.className = 'header-modal-actions';
    closeButton.textContent = 'Close';
    closeButton.className = 'btn btn--closeHeaders';
    closeButton.addEventListener('click', () => closeHeaderEditor(toolId));
    saveButton.textContent = 'Save';
    saveButton.className = 'btn btn--saveHeaders';
    saveButton.addEventListener('click', () => {
        try {
            const updatedHeaders = JSON.parse(headersTextarea.value);
            saveCallback(updatedHeaders);
            closeHeaderEditor(toolId);
        } catch (e) {
            alert('Invalid JSON format for headers.');
            console.error("Header JSON parse error:", e);
        }
    });

    modalActions.appendChild(closeButton);
    modalActions.appendChild(saveButton);
    modalContent.appendChild(modalActions);
    modalContent.appendChild(authTokenDropdown);
    modal.appendChild(modalContent);

    return modal;
}

/**
 * Function to open the header popup.
 */
function openHeaderEditor(toolId) {
    const modal = document.getElementById(`header-modal-${toolId}`);
    if (modal) {
        modal.style.display = 'block';
    }
}

/**
 * Function to close the header popup.
 */
function closeHeaderEditor(toolId) {
    const modal = document.getElementById(`header-modal-${toolId}`);
    if (modal) {
        modal.style.display = 'none';
    }
}

/**
 * Creates a dropdown element showing information on how to extract Google auth tokens.
 * @return {HTMLDetailsElement} The details element representing the dropdown.
 */
function createAuthTokenInfoDropdown() {
    const details = document.createElement('details');
    const summary = document.createElement('summary');
    const content = document.createElement('div');

    details.className = 'auth-token-details';
    details.appendChild(summary);
    summary.textContent = 'How to extract Google OAuth ID Token manually';
    content.className = 'auth-token-content';

    // auth instruction dropdown
    const tabButtons = document.createElement('div');
    const leftTab = document.createElement('button');
    const rightTab = document.createElement('button');
    
    tabButtons.className = 'auth-tab-group';
    leftTab.className = 'auth-tab-picker active';
    leftTab.textContent = 'With Standard Account';
    leftTab.setAttribute('data-tab', 'standard');
    rightTab.className = 'auth-tab-picker';
    rightTab.textContent = 'With Service Account';
    rightTab.setAttribute('data-tab', 'service');

    tabButtons.appendChild(leftTab);
    tabButtons.appendChild(rightTab);
    content.appendChild(tabButtons);

    const tabContentContainer = document.createElement('div');
    const standardAccInstructions = document.createElement('div');
    const serviceAccInstructions = document.createElement('div');

    standardAccInstructions.id = 'auth-tab-standard';
    standardAccInstructions.className = 'auth-tab-content active'; 
    standardAccInstructions.innerHTML = AUTH_TOKEN_INSTRUCTIONS_STANDARD;
    serviceAccInstructions.id = 'auth-tab-service';
    serviceAccInstructions.className = 'auth-tab-content';
    serviceAccInstructions.innerHTML = AUTH_TOKEN_INSTRUCTIONS_SERVICE_ACCOUNT;

    tabContentContainer.appendChild(standardAccInstructions);
    tabContentContainer.appendChild(serviceAccInstructions);
    content.appendChild(tabContentContainer);

    // switching tabs logic
    const tabBtns = [leftTab, rightTab];
    const tabContents = [standardAccInstructions, serviceAccInstructions];

    tabBtns.forEach(btn => {
        btn.addEventListener('click', () => {
            // deactivate all buttons and contents
            tabBtns.forEach(b => b.classList.remove('active'));
            tabContents.forEach(c => c.classList.remove('active'));

            btn.classList.add('active');

            const tabId = btn.getAttribute('data-tab');
            const activeContent = content.querySelector(`#auth-tab-${tabId}`);
            if (activeContent) {
                activeContent.classList.add('active');
            }
        });
    });

    details.appendChild(content);
    return details;
}

/**
 * Attaches right-edge, bottom-edge, and bottom-right corner resize handles
 * to the tool info column and description box.
 */
function attachToolInfoResizeHandles(toolInfoContainer, descBox, gridContainer) {
    const rightHandle = document.createElement('div');
    rightHandle.className = 'col-resize-handle col-resize-right';
    rightHandle.title = 'Drag to resize column width';

    const bottomHandle = document.createElement('div');
    bottomHandle.className = 'col-resize-handle col-resize-bottom';
    bottomHandle.title = 'Drag to resize description height';

    const cornerHandle = document.createElement('div');
    cornerHandle.className = 'col-resize-handle col-resize-corner';
    cornerHandle.title = 'Drag to resize width and height';

    toolInfoContainer.appendChild(rightHandle);
    toolInfoContainer.appendChild(bottomHandle);
    toolInfoContainer.appendChild(cornerHandle);

    const setupDrag = (handle, resizeWidth, resizeHeight, cursor) => {
        handle.addEventListener('mousedown', (e) => {
            if (e.button !== 0) return;
            e.preventDefault();
            e.stopPropagation();

            const startX = e.clientX;
            const startY = e.clientY;
            const startWidth = toolInfoContainer.offsetWidth;
            const startHeight = descBox.offsetHeight;

            handle.classList.add('active');
            document.body.style.cursor = cursor;
            document.body.style.userSelect = 'none';

            const onMouseMove = (moveEvent) => {
                if (resizeWidth) {
                    const maxWidth = Math.max(200, gridContainer.clientWidth - 220);
                    const newWidth = Math.max(200, Math.min(startWidth + (moveEvent.clientX - startX), maxWidth));
                    toolInfoContainer.style.width = `${newWidth}px`;
                }
                if (resizeHeight) {
                    const newHeight = Math.max(100, startHeight + (moveEvent.clientY - startY));
                    descBox.style.maxHeight = 'none';
                    descBox.style.height = `${newHeight}px`;
                }
            };

            const onMouseUp = () => {
                document.removeEventListener('mousemove', onMouseMove);
                document.removeEventListener('mouseup', onMouseUp);
                handle.classList.remove('active');
                document.body.style.cursor = '';
                document.body.style.userSelect = '';
            };

            document.addEventListener('mousemove', onMouseMove);
            document.addEventListener('mouseup', onMouseUp);
        });
    };

    setupDrag(rightHandle, true, false, 'ew-resize');
    setupDrag(bottomHandle, false, true, 'ns-resize');
    setupDrag(cornerHandle, true, true, 'nwse-resize');
}

/**
 * Renders the tool display area.
 */
export function renderToolInterface(tool, containerElement) {
    activeTool = tool;
    const TOOL_ID = tool.id;
    containerElement.replaceChildren();

    let lastResults = null;
    let currentHeaders = {
        "Content-Type": "application/json"
    };
    activeHeaders = currentHeaders;
    toolHeadersMap.set(TOOL_ID, currentHeaders);

    // function to update lastResults so we can toggle json
    const updateLastResults = (newResults) => {
        lastResults = newResults;
    };
    activeUpdateLastResults = updateLastResults;
    const updateCurrentHeaders = (newHeaders) => {
        currentHeaders = newHeaders;
        activeHeaders = newHeaders;
        toolHeadersMap.set(TOOL_ID, newHeaders);
        const newModal = createHeaderEditorModal(TOOL_ID, currentHeaders, tool.parameters, tool.authRequired, updateCurrentHeaders);
        containerElement.appendChild(newModal);
    };

    const gridContainer = document.createElement('div');
    gridContainer.className = 'tool-details-grid';

    const toolInfoContainer = document.createElement('div');
    const nameBox = document.createElement('div');
    const descBox = document.createElement('div');

    const isAppTool = Boolean(tool.ui && tool.ui.resourceUri);
    nameBox.className = 'tool-box tool-name';
    const nameHeader = document.createElement('h5');
    nameHeader.textContent = 'Name:';
    const nameContainer = document.createElement('div');
    nameContainer.className = 'tool-name-container';
    const nameParagraph = document.createElement('p');
    nameParagraph.textContent = tool.name;
    nameContainer.appendChild(nameParagraph);
    if (isAppTool) {
        const badge = document.createElement('span');
        badge.className = 'mcp-app-badge';
        badge.title = `MCP App (${tool.ui.resourceUri})`;
        badge.textContent = 'MCP App (UI)';
        nameContainer.appendChild(badge);
    }
    nameBox.appendChild(nameHeader);
    nameBox.appendChild(nameContainer);
    descBox.className = 'tool-box tool-description';
    const descHeader = document.createElement('h5');
    descHeader.textContent = 'Description:';
    const descParagraph = document.createElement('p');
    descParagraph.textContent = tool.description;
    descBox.appendChild(descHeader);
    descBox.appendChild(descParagraph);

    toolInfoContainer.className = 'tool-info';
    toolInfoContainer.appendChild(nameBox);
    toolInfoContainer.appendChild(descBox);
    attachToolInfoResizeHandles(toolInfoContainer, descBox, gridContainer);
    gridContainer.appendChild(toolInfoContainer);

    const DISLCAIMER_INFO = "*Checked parameters are sent with the value from their text field. Empty fields will be sent as an empty string. To exclude a parameter, uncheck it."
    const paramsContainer = document.createElement('div');
    const form = document.createElement('form');
    const paramsHeader = document.createElement('div');
    const disclaimerText = document.createElement('div');

    paramsContainer.className = 'tool-params tool-box';
    const paramsTitle = document.createElement('h5');
    paramsTitle.textContent = 'Parameters:';
    paramsContainer.appendChild(paramsTitle);
    paramsHeader.className = 'params-header';
    paramsContainer.appendChild(paramsHeader);
    disclaimerText.textContent = DISLCAIMER_INFO;
    disclaimerText.className = 'params-disclaimer'; 
    paramsContainer.appendChild(disclaimerText);

    form.id = `tool-params-form-${TOOL_ID}`;

    tool.parameters.forEach(param => {
        form.appendChild(createParamInput(param, TOOL_ID));
    });
    paramsContainer.appendChild(form);
    gridContainer.appendChild(paramsContainer);

    containerElement.appendChild(gridContainer);

    const RESPONSE_AREA_ID = `tool-response-area-${TOOL_ID}`;
    const runButtonContainer = document.createElement('div');
    const editHeadersButton = document.createElement('button');
    const runButton = document.createElement('button');

    editHeadersButton.className = 'btn btn--editHeaders';
    editHeadersButton.textContent = 'Edit Headers';
    editHeadersButton.addEventListener('click', () => openHeaderEditor(TOOL_ID));
    runButtonContainer.className = 'run-button-container';
    runButtonContainer.appendChild(editHeadersButton);

    runButton.className = 'btn btn--run';
    runButton.textContent = 'Run Tool';
    runButtonContainer.appendChild(runButton);
    containerElement.appendChild(runButtonContainer);

    // response Area (bottom)
    const responseContainer = document.createElement('div');
    const responseHeaderControls = document.createElement('div');
    const responseHeader = document.createElement('h5');
    const responseArea = document.createElement('textarea');

    responseContainer.className = 'tool-response tool-box';
    responseHeaderControls.className = 'response-header-controls';
    responseHeader.textContent = 'Response:';
    responseHeaderControls.appendChild(responseHeader);

    // Tab switcher for MCP Apps
    let appContainer = null;
    let iframeElement = null;
    let appStatusElement = null;

    if (isAppTool) {
        const viewTabs = document.createElement('div');
        viewTabs.className = 'response-view-tabs';

        const tabApp = document.createElement('button');
        tabApp.className = 'response-view-tab active';
        tabApp.textContent = 'Visual App';

        const tabJson = document.createElement('button');
        tabJson.className = 'response-view-tab';
        tabJson.textContent = 'Raw JSON';

        viewTabs.appendChild(tabApp);
        viewTabs.appendChild(tabJson);
        responseHeaderControls.appendChild(viewTabs);

        appContainer = document.createElement('div');
        appContainer.className = 'mcp-app-container';
        appContainer.id = `mcp-app-container-${TOOL_ID}`;

        const appTopBar = document.createElement('div');
        appTopBar.className = 'mcp-app-topbar';

        const uriInfo = document.createElement('div');
        uriInfo.className = 'mcp-app-uri';
        uriInfo.innerHTML = `<span>Resource:</span> <code>${escapeHtml(tool.ui.resourceUri)}</code>`;

        appStatusElement = document.createElement('div');
        appStatusElement.className = 'mcp-app-status';
        appStatusElement.textContent = 'App Ready';

        const reloadBtn = document.createElement('button');
        reloadBtn.className = 'mcp-app-reload-btn';
        reloadBtn.innerHTML = '↻ Reload';
        reloadBtn.style.marginLeft = 'auto';
        reloadBtn.style.padding = '4px 10px';
        reloadBtn.style.fontSize = '12px';
        reloadBtn.style.cursor = 'pointer';
        reloadBtn.style.background = '#f1f3f4';
        reloadBtn.style.color = '#5f6368';
        reloadBtn.style.border = '1px solid #dadce0';
        reloadBtn.style.borderRadius = '4px';
        reloadBtn.style.fontWeight = '500';
        reloadBtn.addEventListener('click', () => {
            loadAppResource(tool.ui.resourceUri, iframeElement, appStatusElement, currentHeaders);
        });

        const exitFullscreenBtn = document.createElement('button');
        exitFullscreenBtn.className = 'mcp-app-exit-fullscreen-btn';
        exitFullscreenBtn.innerHTML = '⤓ Exit Fullscreen';
        exitFullscreenBtn.style.display = 'none';
        exitFullscreenBtn.style.marginLeft = '10px';
        exitFullscreenBtn.style.padding = '4px 10px';
        exitFullscreenBtn.style.fontSize = '12px';
        exitFullscreenBtn.style.cursor = 'pointer';
        exitFullscreenBtn.style.background = '#e8f0fe';
        exitFullscreenBtn.style.color = '#1a73e8';
        exitFullscreenBtn.style.border = '1px solid #1a73e8';
        exitFullscreenBtn.style.borderRadius = '4px';
        exitFullscreenBtn.style.fontWeight = '500';
        exitFullscreenBtn.addEventListener('click', () => {
            setAppDisplayMode(appContainer, iframeElement, 'inline');
            if (iframeElement && iframeElement.contentWindow) {
                iframeElement.contentWindow.postMessage({
                    jsonrpc: '2.0',
                    method: 'ui/notifications/host-context-changed',
                    params: { displayMode: 'inline' }
                }, '*');
            }
        });

        appTopBar.appendChild(uriInfo);
        appTopBar.appendChild(appStatusElement);
        appTopBar.appendChild(reloadBtn);
        appTopBar.appendChild(exitFullscreenBtn);
        appContainer.appendChild(appTopBar);

        iframeElement = document.createElement('iframe');
        iframeElement.id = `mcp-app-iframe-${TOOL_ID}`;
        iframeElement.className = 'mcp-app-iframe';
        iframeElement.title = `MCP App - ${tool.name}`;
        iframeElement.setAttribute('sandbox', 'allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-storage-access-by-user-activation');
        iframeElement.setAttribute('allow', 'fullscreen; clipboard-read; clipboard-write');
        appContainer.appendChild(iframeElement);

        tabApp.addEventListener('click', (e) => {
            e.preventDefault();
            tabApp.classList.add('active');
            tabJson.classList.remove('active');
            appContainer.style.display = 'flex';
            appContainer.style.flexDirection = 'column';
            responseArea.style.display = 'none';
        });

        tabJson.addEventListener('click', (e) => {
            e.preventDefault();
            tabJson.classList.add('active');
            tabApp.classList.remove('active');
            appContainer.style.display = 'none';
            responseArea.style.display = 'block';
        });

        // Pre-fetch the resource HTML
        loadAppResource(tool.ui.resourceUri, iframeElement, appStatusElement, currentHeaders);
    }

    // prettify box
    const PRETTIFY_ID = `prettify-${TOOL_ID}`;
    const prettifyDiv = document.createElement('div');
    const prettifyLabel = document.createElement('label');
    const prettifyCheckbox = document.createElement('input');

    prettifyDiv.className = 'prettify-container';
    prettifyLabel.setAttribute('for', PRETTIFY_ID);
    prettifyLabel.textContent = 'Prettify JSON';
    prettifyLabel.className = 'prettify-label';

    prettifyCheckbox.type = 'checkbox';
    prettifyCheckbox.id = PRETTIFY_ID;
    prettifyCheckbox.checked = true;
    prettifyCheckbox.className = 'prettify-checkbox';

    prettifyDiv.appendChild(prettifyLabel);
    prettifyDiv.appendChild(prettifyCheckbox);

    responseHeaderControls.appendChild(prettifyDiv);
    responseContainer.appendChild(responseHeaderControls);

    if (appContainer) {
        responseContainer.appendChild(appContainer);
    }

    responseArea.id = RESPONSE_AREA_ID;
    responseArea.readOnly = true;
    responseArea.placeholder = 'Results will appear here...';
    responseArea.className = 'tool-response-area';
    responseArea.rows = 10;
    if (isAppTool) {
        responseArea.style.display = 'none'; // Default to visual app view for App tools
    }
    responseContainer.appendChild(responseArea);

    containerElement.appendChild(responseContainer);

    // create and append the header editor modal
    const headerModal = createHeaderEditorModal(TOOL_ID, currentHeaders, tool.parameters, tool.authRequired, updateCurrentHeaders);
    containerElement.appendChild(headerModal);

    prettifyCheckbox.addEventListener('change', () => {
        if (lastResults) {
            displayResults(lastResults, responseArea, prettifyCheckbox.checked);
        }
    });

    runButton.addEventListener('click', (event) => {
        event.preventDefault();
        handleRunTool(TOOL_ID, form, responseArea, tool.parameters, prettifyCheckbox, updateLastResults, currentHeaders, tool.ui);
    });
}

/**
 * Helper function to transition MCP App container between inline and fullscreen.
 */
function setAppDisplayMode(mcpContainer, iframeElement, mode) {
    const container = mcpContainer || iframeElement?.closest('.mcp-app-container') || document.querySelector('.mcp-app-container');
    const iframe = iframeElement || container?.querySelector('.mcp-app-iframe') || document.querySelector('.mcp-app-iframe');
    const exitBtn = container?.querySelector('.mcp-app-exit-fullscreen-btn');

    if (mode === 'fullscreen') {
        if (container) {
            container.classList.add('mcp-app-fullscreen');
            container.style.cssText = 'position: fixed !important; top: 0 !important; left: 0 !important; right: 0 !important; bottom: 0 !important; width: 100vw !important; height: 100vh !important; max-width: 100vw !important; max-height: 100vh !important; z-index: 2147483647 !important; margin: 0 !important; padding: 0 !important; border: none !important; border-radius: 0 !important; display: flex !important; flex-direction: column !important; background-color: #ffffff !important; box-sizing: border-box !important;';
        }
        if (iframe) {
            iframe.style.cssText = 'width: 100% !important; height: 100% !important; flex: 1 1 100% !important; min-height: 0 !important; border: none !important; box-sizing: border-box !important;';
        }
        if (exitBtn) {
            exitBtn.style.display = 'inline-block';
        }
        document.body.classList.add('mcp-app-fullscreen-active');
    } else {
        if (container) {
            container.classList.remove('mcp-app-fullscreen');
            container.removeAttribute('style');
            container.style.display = 'flex';
            container.style.flexDirection = 'column';
        }
        if (iframe) {
            iframe.removeAttribute('style');
        }
        if (exitBtn) {
            exitBtn.style.display = 'none';
        }
        document.body.classList.remove('mcp-app-fullscreen-active');
    }

    if (iframe && iframe.contentWindow) {
        iframe.contentWindow.postMessage({
            jsonrpc: '2.0',
            method: 'ui/notifications/host-context-changed',
            params: {
                displayMode: mode,
                availableDisplayModes: Array.from(SUPPORTED_DISPLAY_MODES)
            }
        }, '*');
        iframe.contentWindow.postMessage({
            type: 'ui/host_context_changed',
            displayMode: mode,
            availableDisplayModes: Array.from(SUPPORTED_DISPLAY_MODES)
        }, '*');
    }
}

// Global diagnostics registry exposed for automated E2E verification and developer inspection
const pendingInspectRequests = new Map();
if (typeof window !== 'undefined') {
    if (!window.__MCP_PLAYGROUND_DIAGNOSTICS__) {
        window.__MCP_PLAYGROUND_DIAGNOSTICS__ = {};
    }
    window.__MCP_INSPECT_IFRAME__ = function(toolId, timeoutMs = 3000) {
        return new Promise((resolve) => {
            const iframe = document.getElementById(`mcp-app-iframe-${toolId}`) || document.querySelector('.mcp-app-iframe');
            const diag = window.__MCP_PLAYGROUND_DIAGNOSTICS__?.[toolId] || null;
            if (!iframe || !iframe.contentWindow) {
                resolve({ ok: false, error: 'Iframe not found', diagnostics: diag, dom: null });
                return;
            }
            const reqId = `inspect-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
            const timer = setTimeout(() => {
                pendingInspectRequests.delete(reqId);
                resolve({ ok: false, error: 'Inspect timeout', diagnostics: diag, dom: null });
            }, timeoutMs);
            pendingInspectRequests.set(reqId, (domSnapshot) => {
                clearTimeout(timer);
                resolve({ ok: true, diagnostics: window.__MCP_PLAYGROUND_DIAGNOSTICS__?.[toolId] || diag, dom: domSnapshot });
            });
            iframe.contentWindow.postMessage({ type: 'ui/sandbox-inspect-request', id: reqId }, '*');
        });
    };
}

function getOrResetDiagnostics(toolId, cspHeader = '') {
    const entry = {
        toolId,
        enforcedCsp: cspHeader,
        cspViolations: [],
        runtimeErrors: [],
        initialized: false,
        lastUpdated: new Date().toISOString()
    };
    if (typeof window !== 'undefined') {
        window.__MCP_PLAYGROUND_DIAGNOSTICS__[toolId] = entry;
    }
    return entry;
}

/**
 * Validates and normalizes an origin from `_meta.ui.csp` to a strict http/https origin.
 * Returns null if the entry is malformed or contains paths, queries, fragments,
 * userinfo, whitespace, control characters, CSP delimiters, or bare/malformed wildcards
 * (such as `https://*` or `https://*.com`; only single leading subdomain wildcards like
 * `https://*.example.com` are permitted).
 */
function sanitizeCspOrigin(raw) {
    if (typeof raw !== 'string') return null;
    const trimmed = raw.trim();
    if (!trimmed || /[\s\x00-\x1f\x7f;,'"<>\\?#@%]/.test(trimmed)) {
        return null;
    }
    try {
        const parsed = new URL(trimmed);
        if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
            return null;
        }
        if (parsed.username || parsed.password || parsed.search || parsed.hash || parsed.pathname !== '/') {
            return null;
        }
        const host = parsed.hostname;
        if (!host || !parsed.origin || parsed.origin === 'null') {
            return null;
        }
        if (host.includes('*')) {
            const suffix = host.slice(2);
            if (!host.startsWith('*.') || !suffix || suffix.startsWith('.') || suffix.endsWith('.') || suffix.includes('*') || !suffix.includes('.')) {
                return null;
            }
        }
        if (/[\s\x00-\x1f\x7f;,'"<>\\?#@%]/.test(parsed.origin)) {
            return null;
        }
        return parsed.origin;
    } catch {
        return null;
    }
}

function sanitizeCspOriginList(domains) {
    if (!Array.isArray(domains)) return [];
    const sanitized = new Set();
    for (const entry of domains) {
        const origin = sanitizeCspOrigin(entry);
        if (origin) {
            sanitized.add(origin);
        }
    }
    return Array.from(sanitized);
}

/**
 * Constructs a standard Content Security Policy string according to SEP-1865.
 * Relies strictly on sanitized server-provided `_meta.ui.csp` origins.
 */
function constructCsp(csp) {
    const connectOrigins = sanitizeCspOriginList(csp?.connectDomains);
    const resourceOrigins = sanitizeCspOriginList(csp?.resourceDomains);
    const frameOrigins = sanitizeCspOriginList(csp?.frameDomains);
    const baseUriOrigins = sanitizeCspOriginList(csp?.baseUriDomains);

    const connect = connectOrigins.join(' ');
    const resource = resourceOrigins.join(' ');
    const frame = frameOrigins.length > 0 ? frameOrigins.join(' ') : "'none'";
    const baseUri = baseUriOrigins.length > 0 ? baseUriOrigins.join(' ') : "'self'";

    const hostname = (typeof window !== 'undefined' && window.location && window.location.hostname) ? window.location.hostname : '';
    const strictNoEval = (typeof window !== 'undefined') && Boolean(window.__MCP_STRICT_NO_EVAL__);
    const strictNoInline = (typeof window !== 'undefined') && Boolean(window.__MCP_STRICT_NO_INLINE_SCRIPT__);
    const isLocalDev = (hostname === 'localhost' ||
                        hostname === '127.0.0.1' ||
                        hostname.endsWith('.googlers.com')) &&
                       !strictNoEval;
    const scriptEvalDirective = isLocalDev ? " 'unsafe-eval'" : '';
    const scriptInlineDirective = strictNoInline ? '' : " 'unsafe-inline'";

    return `default-src 'none'; script-src 'self'${scriptInlineDirective}${scriptEvalDirective} ${resource}; style-src 'self' 'unsafe-inline' ${resource}; connect-src 'self' ${connect}; img-src 'self' data: ${resource}; font-src 'self' ${resource}; media-src 'self' data: ${resource}; frame-src ${frame}; object-src 'none'; base-uri ${baseUri};`.replace(/\s+/g, ' ').trim();
}

/**
 * Injects a pre-CSP diagnostic telemetry hook and the Content-Security-Policy
 * meta tag into the raw HTML. Placing the diagnostic script immediately before
 * the CSP meta tag ensures telemetry continues to work even when 'unsafe-inline'
 * is omitted from script-src.
 */
function injectCspIntoHtml(html, cspHeader) {
    const rawHtml = String(html || '');
    const policy = String(cspHeader || '');
    const diagnosticScriptBody = `(function(){
  var telemetry = window.__MCP_SANDBOX_TELEMETRY__ = { cspViolations: [], runtimeErrors: [] };
  function report(kind, detail) {
    try {
      if (kind === 'csp-violation') telemetry.cspViolations.push(detail);
      else telemetry.runtimeErrors.push(detail);
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: 'ui/sandbox-diagnostic', kind: kind, detail: detail }, '*');
      }
    } catch (err) {}
  }
  document.addEventListener('securitypolicyviolation', function(e) {
    report('csp-violation', {
      effectiveDirective: e.effectiveDirective,
      violatedDirective: e.violatedDirective,
      blockedURI: e.blockedURI,
      sourceFile: e.sourceFile,
      lineNumber: e.lineNumber,
      columnNumber: e.columnNumber,
      sample: e.sample || ''
    });
  });
  window.addEventListener('error', function(e) {
    if (e && e.target && (e.target.tagName === 'SCRIPT' || e.target.tagName === 'LINK')) {
      report('runtime-error', {
        message: 'Failed to load resource: ' + (e.target.src || e.target.href || e.target.tagName),
        source: e.target.src || e.target.href || ''
      });
      return;
    }
    var msg = e && e.message ? String(e.message) : '';
    if (msg.indexOf('ResizeObserver loop') !== -1) return;
    report('runtime-error', {
      message: msg || 'Uncaught error',
      filename: (e && e.filename) || '',
      lineno: (e && e.lineno) || 0
    });
  }, true);
  window.addEventListener('unhandledrejection', function(e) {
    var reason = e && e.reason ? (e.reason.stack || e.reason.message || String(e.reason)) : 'Unhandled promise rejection';
    report('runtime-error', { message: String(reason) });
  });
  window.addEventListener('message', function(e) {
    var d = e && e.data;
    if (d && typeof d === 'object' && d.type === 'ui/sandbox-inspect-request' && d.id) {
      try {
        var rootEl = (document.body && document.body.firstElementChild) || document.body;
        var snapshot = {
          rootChildCount: rootEl ? rootEl.children.length : 0,
          svgCount: document.querySelectorAll('svg').length,
          buttonCount: document.querySelectorAll('button').length,
          bodyHeight: document.body ? document.body.scrollHeight : 0,
          textPreview: rootEl ? String(rootEl.innerText || '').replace(/\\s+/g, ' ').trim().slice(0, 600) : '',
          cspViolations: telemetry.cspViolations,
          runtimeErrors: telemetry.runtimeErrors
        };
        window.parent.postMessage({ type: 'ui/sandbox-inspect-response', id: d.id, dom: snapshot }, '*');
      } catch (err) {
        window.parent.postMessage({ type: 'ui/sandbox-inspect-response', id: d.id, error: String(err) }, '*');
      }
    }
  });
  var OrigWorker = window.Worker;
  if (typeof OrigWorker === 'function') {
    window.Worker = function(scriptURL, options) {
      var urlStr = String(scriptURL || '');
      if (urlStr.indexOf('blob:') === 0) {
        var detail = {
          effectiveDirective: 'worker-src',
          violatedDirective: "default-src 'none'",
          blockedURI: urlStr,
          sourceFile: 'sandbox-parity-guard',
          lineNumber: 0,
          sample: 'new Worker(blob:...)'
        };
        report('csp-violation', detail);
        throw new DOMException("Refused to create a worker from '" + urlStr + "' because it violates Content Security Policy.", "SecurityError");
      }
      return new OrigWorker(scriptURL, options);
    };
    window.Worker.prototype = OrigWorker.prototype;
  }
})();`;

    if (typeof DOMParser === 'function') {
        try {
            const doc = new DOMParser().parseFromString(rawHtml, 'text/html');
            if (doc && doc.documentElement) {
                let head = doc.head;
                if (!head) {
                    head = doc.createElement('head');
                    doc.documentElement.insertBefore(head, doc.body || doc.documentElement.firstChild);
                } else if (doc.documentElement.firstElementChild !== head) {
                    doc.documentElement.insertBefore(head, doc.documentElement.firstChild);
                }

                const scriptEl = doc.createElement('script');
                scriptEl.textContent = diagnosticScriptBody;

                const metaEl = doc.createElement('meta');
                metaEl.setAttribute('http-equiv', 'Content-Security-Policy');
                metaEl.setAttribute('content', policy);

                const firstChild = head.firstChild;
                head.insertBefore(metaEl, firstChild);
                head.insertBefore(scriptEl, metaEl);

                return '<!DOCTYPE html>\n' + doc.documentElement.outerHTML;
            }
        } catch {
            // Fall back to comment-stripped structural injection below.
        }
    }

    // Only escape & and " so that single-quoted CSP keywords ('self', 'unsafe-inline') are preserved literally.
    const safeCspHeader = policy.replace(/&/g, '&amp;').replace(/"/g, '&quot;');
    const metaTag = `<script>${diagnosticScriptBody}</script><meta http-equiv="Content-Security-Policy" content="${safeCspHeader}">`;
    const cleaned = rawHtml.replace(/<!--[\s\S]*?(?:-->|$)/g, '');
    const headMatch = cleaned.match(/<head\b[^>]*>/i);
    const earlyTagMatch = cleaned.match(/<(?:script|link|style|meta|base|iframe|object|embed|svg|img|video|audio)\b/i);

    if (headMatch && (!earlyTagMatch || headMatch.index < earlyTagMatch.index)) {
        const index = headMatch.index + headMatch[0].length;
        return cleaned.slice(0, index) + '\n  ' + metaTag + cleaned.slice(index);
    }
    const htmlMatch = cleaned.match(/<html\b[^>]*>/i);
    if (htmlMatch && (!earlyTagMatch || htmlMatch.index < earlyTagMatch.index)) {
        const index = htmlMatch.index + htmlMatch[0].length;
        return cleaned.slice(0, index) + '\n<head>' + metaTag + '</head>' + cleaned.slice(index);
    }
    const doctypeMatch = cleaned.match(/^\s*<!doctype\b[^>]*>/i);
    if (doctypeMatch && (!earlyTagMatch || doctypeMatch[0].length <= earlyTagMatch.index)) {
        const index = doctypeMatch[0].length;
        return cleaned.slice(0, index) + '\n<head>' + metaTag + '</head>' + cleaned.slice(index);
    }
    return '<head>' + metaTag + '</head>\n' + cleaned;
}

/**
 * Loads the HTML content for an MCP App resource into an iframe.
 */
async function loadAppResource(uri, iframeElement, statusElement, headers) {
    if (!uri || !iframeElement) return;
    const toolId = iframeElement.id ? iframeElement.id.replace('mcp-app-iframe-', '') : uri;
    try {
        if (statusElement) {
            statusElement.textContent = 'Loading resource...';
            statusElement.style.color = '';
            statusElement.style.fontWeight = '';
        }
        const response = await fetch('/mcp', {
            method: 'POST',
            headers: createMcpHeaders('resources/read', uri, headers),
            body: JSON.stringify(createMcpRequestBody('resources/read', { uri: uri }, 'read-resource'))
        });
        if (!response.ok) {
            throw new Error(`HTTP error ${response.status}`);
        }
        const data = await response.json();
        if (data.error) {
            throw new Error(data.error.message || 'Unknown MCP error');
        }
        if (data.result && data.result.contents && data.result.contents.length > 0) {
            const resContent = data.result.contents[0];
            if (resContent.text) {
                const csp = resContent._meta?.ui?.csp || data.result?._meta?.ui?.csp;
                const cspHeader = constructCsp(csp);
                getOrResetDiagnostics(toolId, cspHeader);
                const finalHtml = injectCspIntoHtml(resContent.text, cspHeader);

                iframeElement.srcdoc = finalHtml;
                if (statusElement) {
                    const resourceDomains = Array.isArray(csp?.resourceDomains) ? csp.resourceDomains : [];
                    const connectDomains = Array.isArray(csp?.connectDomains) ? csp.connectDomains : [];
                    const domains = resourceDomains.concat(connectDomains);
                    if (domains.length > 0) {
                        statusElement.title = `Enforced CSP: ${cspHeader}`;
                        statusElement.textContent = 'App Ready (CSP Enforced)';
                    } else {
                        statusElement.textContent = 'App Ready (Restricted CSP)';
                    }
                }
            } else {
                throw new Error('Resource content text is empty');
            }
        } else {
            throw new Error('No resource contents returned');
        }
    } catch (e) {
        console.error('Error fetching UI resource:', e);
        if (statusElement) statusElement.textContent = `Error loading resource: ${e.message}`;
    }
}

// MCP Apps Host Protocol Handshake handler
window.addEventListener('message', (event) => {
    const data = event.data;
    const sender = event.source;
    const senderOrigin = (event.origin && event.origin !== 'null') ? event.origin : '*';

    // Verify that the sender is one of our managed iframes to prevent unauthorized cross-document message attacks
    let matchingIframe = null;
    try {
        const iframes = Array.from(document.querySelectorAll('.mcp-app-iframe'));
        matchingIframe = iframes.find(f => f.contentWindow === sender);
    } catch (e) {
        // Ignore cross-origin access errors
    }

    if (!matchingIframe) {
        return;
    }

    if (data && typeof data === 'object') {
        const toolId = matchingIframe.id ? matchingIframe.id.replace('mcp-app-iframe-', '') : '';
        if (data.type === 'ui/sandbox-inspect-response') {
            if (typeof data.id === 'string' && pendingInspectRequests.has(data.id)) {
                const resolver = pendingInspectRequests.get(data.id);
                pendingInspectRequests.delete(data.id);
                if (typeof resolver === 'function') {
                    resolver(data.dom || { error: data.error });
                }
            }
            return;
        }
        if (data.type === 'ui/sandbox-diagnostic') {
            const diag = window.__MCP_PLAYGROUND_DIAGNOSTICS__?.[toolId] || getOrResetDiagnostics(toolId);
            diag.lastUpdated = new Date().toISOString();
            if (data.kind === 'csp-violation') {
                diag.cspViolations.push(data.detail);
                console.error(`[MCP Sandbox CSP Violation][${toolId}]`, data.detail);
            } else {
                diag.runtimeErrors.push(data.detail);
                console.error(`[MCP Sandbox Runtime Error][${toolId}]`, data.detail);
            }
            const container = matchingIframe.closest('.mcp-app-container');
            const statusEl = container?.querySelector('.mcp-app-status');
            if (statusEl) {
                const vCount = diag.cspViolations.length;
                const eCount = diag.runtimeErrors.length;
                if (vCount > 0) {
                    const last = diag.cspViolations[vCount - 1];
                    statusEl.textContent = `⚠️ CSP Violation (${vCount})`;
                    statusEl.style.color = '#d93025';
                    statusEl.style.fontWeight = '600';
                    statusEl.title = `CSP Violation: ${last.effectiveDirective} blocked ${last.blockedURI || last.sample || ''}`;
                } else if (eCount > 0) {
                    const last = diag.runtimeErrors[eCount - 1];
                    statusEl.textContent = `⚠️ Runtime Error (${eCount})`;
                    statusEl.style.color = '#e37400';
                    statusEl.style.fontWeight = '600';
                    statusEl.title = `Runtime Error: ${last.message}`;
                }
            }
            return;
        }
        const hasId = data.id !== undefined && data.id !== null;
        console.debug('[MCP Host Received Message]', data);
        if (data.method === 'ui/initialize' && hasId) {
            if (window.__MCP_PLAYGROUND_DIAGNOSTICS__?.[toolId]) {
                window.__MCP_PLAYGROUND_DIAGNOSTICS__[toolId].initialized = true;
            }
            console.debug('Handling MCP Apps initialize request:', data);
            sender?.postMessage({
                jsonrpc: '2.0',
                id: data.id,
                result: {
                    protocolVersion: data.params?.protocolVersion || MCP_PROTOCOL_VERSION,
                    hostInfo: { name: 'MCP Toolbox Playground', version: '1.0.0' },
                    hostCapabilities: {
                        openLinks: {},
                        serverTools: {},
                        serverResources: {}
                    },
                    hostContext: {
                        theme: 'light',
                        displayMode: 'inline',
                        availableDisplayModes: Array.from(SUPPORTED_DISPLAY_MODES),
                        platform: 'web',
                        locale: navigator.language,
                        deviceCapabilities: {
                            touch: false,
                            hover: true
                        }
                    }
                }
            }, senderOrigin);
        } else if (data.method === 'ui/request-display-mode' || data.method === 'requestDisplayMode' || data.type === 'ui/requestDisplayMode' || data.type === 'ui/set_display_mode') {
            console.debug('Handling MCP Apps request-display-mode:', data);
            const requestedMode = data.params?.mode || data.params?.displayMode || data.mode || data.displayMode;
            // The mode is untrusted app input; fall back to 'inline' for anything
            // that is not a supported display mode.
            const mode = SUPPORTED_DISPLAY_MODES.has(requestedMode) ? requestedMode : 'inline';
            // matchingIframe is already resolved at the top of the message handler
            const mcpContainer = matchingIframe?.closest('.mcp-app-container') || document.querySelector('.mcp-app-container');

            setAppDisplayMode(mcpContainer, matchingIframe, mode);

            if (hasId && sender) {
                sender.postMessage({
                    jsonrpc: '2.0',
                    id: data.id,
                    result: { mode: mode }
                }, senderOrigin);
            }
            sender?.postMessage({
                jsonrpc: '2.0',
                method: 'ui/notifications/host-context-changed',
                params: {
                    displayMode: mode,
                    availableDisplayModes: Array.from(SUPPORTED_DISPLAY_MODES)
                }
            }, senderOrigin);
        } else if (data.method === 'ui/open-link' || data.method === 'open-link' || data.type === 'ui/openUrl' || data.type === 'open_link' || data.action === 'open_link') {
            const targetUrl = data.params?.url || data.payload?.url || data.url;
            if (!targetUrl || typeof targetUrl !== 'string') {
                if (hasId && sender) {
                    sender.postMessage({
                        jsonrpc: '2.0',
                        id: data.id,
                        error: {
                            code: -32602,
                            message: 'URL is required and must be a string'
                        }
                    }, senderOrigin);
                }
            } else {
                try {
                    const parsed = new URL(targetUrl, window.location.href);
                    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
                        console.debug('Opening external link requested by MCP App:', parsed.href);
                        const opened = window.open(parsed.href, '_blank', 'noopener,noreferrer');
                        if (!opened) {
                            console.warn('Browser popup blocker prevented opening link:', parsed.href);
                            if (hasId && sender) {
                                sender.postMessage({
                                    jsonrpc: '2.0',
                                    id: data.id,
                                    error: {
                                        code: -32000,
                                        message: 'Browser popup blocker blocked opening external link.'
                                    }
                                }, senderOrigin);
                            }
                        } else if (hasId && sender) {
                            sender.postMessage({
                                jsonrpc: '2.0',
                                id: data.id,
                                result: { success: true }
                            }, senderOrigin);
                        }
                    } else {
                        console.warn('Blocked opening non-http/https URL from MCP App:', targetUrl);
                        if (hasId && sender) {
                            sender.postMessage({
                                jsonrpc: '2.0',
                                id: data.id,
                                error: {
                                    code: -32602,
                                    message: 'Only http and https URLs are allowed'
                                }
                            }, senderOrigin);
                        }
                    }
                } catch (e) {
                    console.error('Invalid URL requested by MCP App:', targetUrl, e);
                    if (hasId && sender) {
                        sender.postMessage({
                            jsonrpc: '2.0',
                            id: data.id,
                            error: {
                                code: -32602,
                                message: `Invalid URL: ${e.message}`
                            }
                        }, senderOrigin);
                    }
                }
            }
        } else if (data.method === 'tools/call' || data.method === 'callTool') {
            console.debug('Handling MCP Apps tools/call request:', data);
            const toolCallParams = data.params || {};
            const toolName = toolCallParams.name;
            const toolArgs = toolCallParams.arguments || {};

            if (!toolName || typeof toolName !== 'string') {
                if (hasId && sender) {
                    sender.postMessage({
                        jsonrpc: '2.0',
                        id: data.id,
                        error: {
                            code: -32602,
                            message: 'Tool name is required and must be a string'
                        }
                    }, senderOrigin);
                }
                return;
            }

            const toolId = matchingIframe ? matchingIframe.id.replace('mcp-app-iframe-', '') : '';
            if (!isAppCallableTool(toolName, toolId)) {
                if (hasId && sender) {
                    sender.postMessage({
                        jsonrpc: '2.0',
                        id: data.id,
                        error: {
                            code: -32601,
                            message: `Unauthorized: App is only permitted to call its associated tool "${toolId}" or tools with "app" visibility`
                        }
                    }, senderOrigin);
                }
                return;
            }
            const toolHeaders = toolHeadersMap.get(toolName) || toolHeadersMap.get(toolId) || activeHeaders;

            fetch('/mcp', {
                method: 'POST',
                headers: createMcpHeaders('tools/call', toolName, toolHeaders),
                body: JSON.stringify(createMcpRequestBody('tools/call', {
                    name: toolName,
                    arguments: toolArgs
                }, hasId ? data.id : 'tool-call'))
            })
            .then(async res => {
                if (!res.ok) {
                    const errorText = await res.text();
                    throw new Error(`HTTP error ${res.status}: ${errorText || res.statusText}`);
                }
                return res.json();
            })
            .then(toolResult => {
                console.debug('Tool call response from server:', toolResult);
                let parsedData = null;
                try {
                    if (toolResult.result && Array.isArray(toolResult.result.content)) {
                        // SQL-backed tools return one text item per row, so collect them all
                        // rather than truncating the result to the first row.
                        const textItems = toolResult.result.content.filter(c => c.type === 'text');
                        if (textItems.length === 1) {
                            parsedData = JSON.parse(textItems[0].text);
                        } else if (textItems.length > 1) {
                            try {
                                parsedData = textItems.map(c => JSON.parse(c.text));
                            } catch {
                                parsedData = textItems.map(c => c.text);
                            }
                        }
                    } else if (toolResult.result) {
                        parsedData = toolResult.result;
                    }
                } catch (e) {
                    parsedData = toolResult.result;
                }

                // A tool can fail either at the JSON-RPC transport level (toolResult.error)
                // or at the tool level (result.isError with the reason in content).
                const isError = !!toolResult.error || toolResult.result?.isError === true;

                let structuredContent;
                if (isError) {
                    // Don't hand back error text as if it were renderable data.
                    structuredContent = undefined;
                } else if (toolResult.result?.structuredContent) {
                    structuredContent = toolResult.result.structuredContent;
                } else if (Array.isArray(parsedData)) {
                    structuredContent = { data: parsedData };
                } else if (parsedData && typeof parsedData === 'object') {
                    structuredContent = parsedData;
                } else if (parsedData !== null) {
                    structuredContent = { result: parsedData };
                } else {
                    structuredContent = {};
                }

                const resultContent = toolResult.result?.content || [
                    { type: 'text', text: toolResult.error ? (toolResult.error.message || JSON.stringify(toolResult.error)) : (typeof toolResult.result === 'string' ? toolResult.result : JSON.stringify(toolResult.result || {})) }
                ];

                // 1. Reply to the app's callServerTool request
                if (hasId && sender) {
                    sender.postMessage({
                        jsonrpc: '2.0',
                        id: data.id,
                        result: {
                            content: resultContent,
                            structuredContent: structuredContent,
                            isError: isError
                        }
                    }, senderOrigin);
                }

                // 2. Only send tool-result notification and update response area if this was the root tool
                if (activeTool && activeTool.name === toolName) {
                    const toolResultNotification = {
                        jsonrpc: '2.0',
                        method: 'ui/notifications/tool-result',
                        params: {
                            content: resultContent,
                            isError: isError,
                            structuredContent: structuredContent
                        }
                    };
                    sender?.postMessage(toolResultNotification, senderOrigin);

                    // 3. Update the playground UI response area
                    const responseArea = document.querySelector('.tool-response-area');
                    const prettifyCheckbox = document.querySelector('.prettify-checkbox');
                    if (responseArea) {
                        updateLastResults(toolResult);
                        displayResults(toolResult, responseArea, prettifyCheckbox ? prettifyCheckbox.checked : false);
                    }
                }
            })
            .catch(err => {
                console.error('Error executing tool call from app:', err);
                if (hasId && sender) {
                    sender.postMessage({
                        jsonrpc: '2.0',
                        id: data.id,
                        error: {
                            code: -32603,
                            message: err.message
                        }
                    }, senderOrigin);
                }
            });
        } else if (data.method === 'ui/notifications/size-changed' || data.method === 'ui/size-changed' || data.type === 'ui/size_changed' || data.type === 'size_changed') {
            const height = data.params?.height ?? data.height;
            // matchingIframe is already resolved at the top of the message handler.
            // The height comes from an untrusted app, so reject anything that is not a
            // finite positive number (e.g. NaN, Infinity, strings, negatives) and clamp
            // the accepted value so an app cannot blow up the playground layout.
            if (matchingIframe && typeof height === 'number' && Number.isFinite(height) && height > 0) {
                const container = matchingIframe.closest('.mcp-app-container');
                if (!container || (!container.classList.contains('mcp-app-fullscreen') && container.style.position !== 'fixed')) {
                    const clampedHeight = Math.min(MAX_APP_IFRAME_HEIGHT, Math.max(MIN_APP_IFRAME_HEIGHT, Math.ceil(height)));
                    matchingIframe.style.height = `${clampedHeight}px`;
                }
            }
        } else if (data.method === 'ping' || data.method === 'ui/ping') {
            if (hasId && event.source) {
                event.source.postMessage({
                    jsonrpc: '2.0',
                    id: data.id,
                    result: {}
                }, '*');
            }
        } else if (hasId && event.source) {
            // General fallback response for any unanswered request to avoid timeout
            console.debug('Acknowledging unhandled MCP Apps request to prevent timeout:', data.method || data.type, data.id);
            event.source.postMessage({
                jsonrpc: '2.0',
                id: data.id,
                result: {}
            }, '*');
        }
    }
});

// Support exiting fullscreen with Escape key
document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
        const fullscreenContainer = document.querySelector('.mcp-app-container.mcp-app-fullscreen') || document.querySelector('.mcp-app-container');
        if (fullscreenContainer && (fullscreenContainer.classList.contains('mcp-app-fullscreen') || fullscreenContainer.style.position === 'fixed')) {
            const iframe = fullscreenContainer.querySelector('.mcp-app-iframe');
            setAppDisplayMode(fullscreenContainer, iframe, 'inline');
            if (iframe && iframe.contentWindow) {
                iframe.contentWindow.postMessage({
                    jsonrpc: '2.0',
                    method: 'ui/notifications/host-context-changed',
                    params: { displayMode: 'inline' }
                }, '*');
            }
        }
    }
});

/**
 * Checks if a specific parameter is marked as included for a given tool.
 * @param {string} toolId The ID of the tool.
 * @param {string} paramName The name of the parameter.
 * @return {boolean|null} True if the parameter's include checkbox is checked,
 *                         False if unchecked, Null if the checkbox element is not found.
 */
export function isParamIncluded(toolId, paramName) {
    const inputId = `param-${toolId}-${paramName}`;
    const includeCheckboxId = `include-${inputId}`;
    const includeCheckbox = document.getElementById(includeCheckboxId);

    if (includeCheckbox && includeCheckbox.type === 'checkbox') {
        return includeCheckbox.checked;
    }

    console.warn(`Include checkbox not found for ID: ${includeCheckboxId}`);
    return null;
}

// Templates for inserting token retrieval instructions into edit header modal
const AUTH_TOKEN_INSTRUCTIONS_SERVICE_ACCOUNT = `
        <p>To obtain a Google OAuth ID token using a service account:</p>
        <ol>
            <li>Make sure you are on the intended SERVICE account (typically contain iam.gserviceaccount.com). Verify by running the command below.
                <pre><code>gcloud auth list</code></pre>
            </li>
            <li>Print an id token with the audience set to your clientID defined in config:
                <pre><code>gcloud auth print-identity-token --audiences=YOUR_CLIENT_ID_HERE</code></pre>
            </li>
            <li>Copy the output token.</li>
            <li>Paste this token into the header in JSON editor. The key should be the name of your auth service followed by <code>_token</code>
                <pre><code>{
  "Content-Type": "application/json",
  "my-google-auth_token": "YOUR_ID_TOKEN_HERE"
}               </code></pre>
            </li>
        </ol>
        <p>This token is typically short-lived.</p>`;

const AUTH_TOKEN_INSTRUCTIONS_STANDARD = `
        <p>To obtain a Google OAuth ID token using a standard account:</p>
        <ol>
            <li>Make sure you are on your intended standard account. Verify by running the command below.
                <pre><code>gcloud auth list</code></pre>
            </li>
            <li>Within your Cloud Console, add the following link to the "Authorized Redirect URIs".</li>
            <pre><code>https://developers.google.com/oauthplayground</code></pre>
            <li>Go to the Google OAuth Playground site: <a href="https://developers.google.com/oauthplayground/" target="_blank">https://developers.google.com/oauthplayground/</a></li>
            <li>In the top right settings menu, select "Use your own OAuth Credentials".</li>
            <li>Input your clientID (from config), along with the client secret from Cloud Console.</li>
            <li>Inside the Google OAuth Playground, select "Google OAuth2 API v2.</li>
            <ul>
                <li>Select "Authorize APIs".</li>
                <li>Select "Exchange Authorization codes for tokens"</li>
                <li>Copy the id_token field provided in the response.</li>
            </ul>
            <li>Paste this token into the header in JSON editor. The key should be the name of your auth service followed by <code>_token</code>
                <pre><code>{
  "Content-Type": "application/json",
  "my-google-auth_token": "YOUR_ID_TOKEN_HERE"
}               </code></pre>
            </li>
        </ol>
        <p>This token is typically short-lived.</p>`;