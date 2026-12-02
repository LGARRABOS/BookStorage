// Bouton œil des pages d'authentification : affiche ou masque le mot de passe.
(function () {
    'use strict';
    function init() {
        var buttons = document.querySelectorAll('[data-auth-password-toggle]');
        Array.prototype.forEach.call(buttons, function (btn) {
            var wrap = btn.closest('.auth-password-wrap');
            var input = wrap && wrap.querySelector('input');
            if (!input) return;
            btn.setAttribute('data-ready', '');
            btn.addEventListener('click', function () {
                var show = input.type === 'password';
                input.type = show ? 'text' : 'password';
                btn.setAttribute('aria-pressed', show ? 'true' : 'false');
                btn.setAttribute('aria-label', show ? btn.dataset.labelHide : btn.dataset.labelShow);
                input.focus({ preventScroll: true });
            });
        });
        // Avant l'envoi, on remet en masqué pour que le navigateur propose d'enregistrer le mot de passe.
        Array.prototype.forEach.call(document.querySelectorAll('.auth-form'), function (form) {
            form.addEventListener('submit', function () {
                Array.prototype.forEach.call(form.querySelectorAll('.auth-password-wrap input'), function (i) { i.type = 'password'; });
            });
        });
    }
    if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
    else init();
})();
