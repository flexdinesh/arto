// The launch page (pwa/launch.html): the service worker answers a cold start
// with it when the server is slow. This asks for the page the user opened; the
// worker hands over the response it is already waiting for. The skeleton
// stays on screen until that page paints.
//
// "launched" tells the worker not to answer with the launch page again;
// pwa.js drops it from the address.
location.replace("/?launched=1");
