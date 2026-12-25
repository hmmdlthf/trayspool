# The WebView2 SDK for the runner's HTML renderer: the Microsoft.Web.WebView2 NuGet package at a
# pinned version, checked against the hash nuget.org publishes for it (its catalog's packageHash,
# SHA-512), unpacked into the build folder once. The loader is linked statically, so no
# WebView2Loader.dll ships. Defines the target `webview2`.

set(WEBVIEW2_VERSION "1.0.4370.26")
set(WEBVIEW2_SHA512 "eb2faf9a00433ffd5879266242df494528f7c397df7622ffbaefd2c08437852832bea727446ba784ebf01861b958eac3a75e741ba30ff098d11bc02d5b9159e7")

set(WEBVIEW2_DIR "${CMAKE_BINARY_DIR}/webview2-${WEBVIEW2_VERSION}")
set(WEBVIEW2_NUPKG "${CMAKE_BINARY_DIR}/microsoft.web.webview2.${WEBVIEW2_VERSION}.nupkg")
set(WEBVIEW2_URL "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/${WEBVIEW2_VERSION}/microsoft.web.webview2.${WEBVIEW2_VERSION}.nupkg")

if(NOT EXISTS "${WEBVIEW2_DIR}/build/native/include/WebView2.h")
  file(DOWNLOAD "${WEBVIEW2_URL}" "${WEBVIEW2_NUPKG}"
    EXPECTED_HASH SHA512=${WEBVIEW2_SHA512}
    TLS_VERIFY ON
    STATUS WEBVIEW2_STATUS)
  list(GET WEBVIEW2_STATUS 0 WEBVIEW2_CODE)
  if(NOT WEBVIEW2_CODE EQUAL 0)
    file(REMOVE "${WEBVIEW2_NUPKG}")
    message(FATAL_ERROR "Downloading the WebView2 SDK ${WEBVIEW2_VERSION} failed: ${WEBVIEW2_STATUS}")
  endif()
  file(REMOVE_RECURSE "${WEBVIEW2_DIR}")
  file(MAKE_DIRECTORY "${WEBVIEW2_DIR}")
  # A .nupkg is a zip; cmake -E tar reads zips.
  execute_process(
    COMMAND "${CMAKE_COMMAND}" -E tar xf "${WEBVIEW2_NUPKG}"
    WORKING_DIRECTORY "${WEBVIEW2_DIR}"
    RESULT_VARIABLE WEBVIEW2_UNPACKED)
  if(NOT WEBVIEW2_UNPACKED EQUAL 0 OR NOT EXISTS "${WEBVIEW2_DIR}/build/native/include/WebView2.h")
    message(FATAL_ERROR "Unpacking the WebView2 SDK ${WEBVIEW2_VERSION} failed")
  endif()
endif()

add_library(webview2 INTERFACE)
target_include_directories(webview2 INTERFACE "${WEBVIEW2_DIR}/build/native/include")
target_link_libraries(webview2 INTERFACE
  "${WEBVIEW2_DIR}/build/native/x64/WebView2LoaderStatic.lib"
  "version.lib")
